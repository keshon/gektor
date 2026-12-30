package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/keshon/gektor/internal/llm"
	"github.com/keshon/gektor/internal/permission"
)

// mayRun reports whether this role is allowed to execute a tool. Unrestricted
// roles allow every name the registry knows.
func (a *Agent) mayRun(name string) bool {
	if a.allowed == nil || a.allowed[name] {
		return true
	}
	if !a.cfg.AllowReadOnlyExtensions {
		return false
	}
	if tool, ok := a.cfg.Tools.lookup(name); ok {
		if extension, ok := tool.(ReadOnly); ok {
			return extension.ReadOnly()
		}
	}
	return false
}

// Argument-sensitive admission is reserved for locally implemented tools. It
// supplements the Plan allowlist; authorization still runs for every call.
func (a *Agent) mayRunCall(name string, args json.RawMessage) bool {
	if a.mayRun(name) {
		return true
	}
	if !a.cfg.AllowReadOnlyExtensions {
		return false
	}
	if tool, ok := a.cfg.Tools.lookup(name); ok {
		if scoped, ok := tool.(ReadOnlyCall); ok {
			return scoped.ReadOnlyCall(args)
		}
	}
	return false
}

// callMutates reports whether a successful call counts as a workspace mutation
// when no observer measured it.
func (a *Agent) callMutates(call llm.ToolCall) bool {
	if slices.Contains(a.cfg.MutatingTools, call.Name) {
		return true
	}
	mutator := a.cfg.Tools.MutatorOf(call.Name)
	return mutator != nil && mutator.Mutates()
}

// validateToolCalls runs serially before any calls are admitted, so newly found
// scoped instructions can withhold mutations before execution begins.
func (a *Agent) validateToolCalls(entries []toolExecution, finishReason string, history []llm.Message) []string {
	var newInstructions []string
	for i := range entries {
		entry := &entries[i]
		call := entry.call
		if entry.err != nil {
			continue
		}

		// Truncated arguments (generation cut off mid-call) are stumps, not
		// calls: executing them fails arg parsing here and 500s backends that
		// parse server-side. Refuse with reissue-smaller guidance instead.
		if !json.Valid(call.Arguments) || call.InputError != "" {
			kind := "invalid"
			guidance := ""
			if finishReason == "length" {
				kind = "truncated"
				guidance = " in smaller calls because the output limit was reached"
			}
			excerpt := TruncateMiddle(string(call.Arguments), 1800)
			entry.err = fmt.Errorf(
				"%s JSON arguments; call %s (%s) was NOT executed. "+
					"Arguments were supplied but could not be parsed, not omitted. "+
					"finish_reason=%q. Reissue complete valid arguments%s. "+
					"Original input excerpt (%d bytes):\n%s",
				kind, call.ID, call.Name, finishReason, guidance, len(call.Arguments), excerpt)
			continue
		}

		// A read-only role is offered the full tool set so a mode switch
		// cannot rewrite the prompt prefix, so refusal has to be explicit:
		// nothing runs, nothing changes, and the model is told what to do
		// instead.
		err := a.cfg.Tools.ValidateCall(call.Name, call.Arguments)
		if err != nil {
			entry.err = err
			continue
		}
		if router, ok := lookupAs[ToolRouter](a.cfg.Tools, call.Name); ok {
			name, args, err := router.ResolveCall(call.Arguments)
			if err == nil && name != "" {
				err = a.cfg.Tools.ValidateCall(name, args)
				if err != nil && strings.HasPrefix(err.Error(), "invalid_arguments:") {
					err = fmt.Errorf("%w\n%s", err, router.SchemaRetryHint())
				}
				if err == nil {
					call.Name, call.Arguments = name, args
					entry.call = call
				}
			}
			if err != nil {
				entry.err = err
				continue
			}
		}
		if !a.mayRunCall(call.Name, call.Arguments) {
			entry.err = fmt.Errorf(
				"this run is read-only: %s is unavailable and nothing was changed - "+
					"state the change as a step in the plan and let the operator apply it", call.Name)
			continue
		}

		if a.cfg.Paths != nil {
			text, loadErr := a.cfg.Paths.Instructions(call.Arguments)
			if loadErr != nil {
				entry.err = fmt.Errorf("load scoped instructions: %w", loadErr)
				continue
			}
			loaded := false
			for _, msg := range history {
				if strings.Contains(msg.Content, text) {
					loaded = true
					break
				}
			}
			if text != "" && !loaded {
				if !slices.Contains(newInstructions, text) {
					newInstructions = append(newInstructions, text)
				}
				if a.cfg.Tools.ModeOf(call.Name) == Exclusive {
					entry.err = fmt.Errorf("new scoped instructions were discovered; nothing was executed. Read the following harness instructions and reconsider this call before retrying")
				}
			}
		}
	}

	return newInstructions
}

// callResources prefers the tool's canonical resources, then the frontend
// resolver, then the ordinary URL/command resource.
func (a *Agent) callResources(call llm.ToolCall) ([]string, error) {
	var resources []string
	tool, known := a.cfg.Tools.lookup(call.Name)
	if known {
		if scoped, ok := tool.(ScopedResources); ok {
			var err error
			resources, err = scoped.Resources(call.Arguments)
			if err != nil {
				return nil, err
			}
		}
	}
	if len(resources) == 0 && a.cfg.Paths != nil {
		var err error
		resources, err = a.cfg.Paths.Resources(call.Name, call.Arguments)
		if err != nil {
			return nil, err
		}
	}
	if len(resources) == 0 {
		args := parseToolArguments(call.Arguments)
		resources = []string{args.permissionResource()}
	}

	binding, bound := tool.(BoundResource)
	if !bound {
		return resources, nil
	}
	target, err := binding.BindingResource()
	if err != nil {
		return nil, err
	}
	if target != "" {
		resources = append(resources, target)
	}
	return resources, nil
}

// Workers update separate entries; recording starts after every worker finishes.
// The inbox mutex guards yielded while calls are being admitted.
type toolBatch struct {
	entries []toolExecution
	yielded bool
}

type toolExecution struct {
	call     llm.ToolCall
	content  string
	err      error
	duration time.Duration
	executed bool
	withheld bool
}

// executeToolCalls validates, executes and records one assistant tool group.
// Adjacent reads overlap; mutations remain in model call order.
func (a *Agent) executeToolCalls(ctx context.Context, st *runState, step int, finishReason string, calls []llm.ToolCall, history []llm.Message) []llm.Message {
	ctx = llm.WithAttachments(ctx, a.snapshot.History, history)
	ctx = context.WithValue(ctx, contextInspectionKey{}, a.inspection)
	batch := toolBatch{entries: make([]toolExecution, len(calls))}
	for i, call := range calls {
		entry := &batch.entries[i]
		entry.call = call
	}

	if a.cfg.OnProgress != nil {
		a.cfg.OnProgress(llm.Progress{Phase: "tools", Detail: fmt.Sprintf("executing %d tool calls", len(calls))})
	}
	instructions := a.validateToolCalls(batch.entries, finishReason, history)
	a.runToolBatch(ctx, st, &batch)
	return a.recordToolBatch(ctx, st, &batch, finishReason, history, instructions)
}

func (a *Agent) toolCallsUsed() int { return a.priorToolCalls + a.report.ToolsExecuted }

func (a *Agent) runToolBatch(ctx context.Context, st *runState, batch *toolBatch) {
	remaining := a.cfg.MaxToolCalls - a.toolCallsUsed()
	runOne := func(i int) {
		entry := &batch.entries[i]
		call := entry.call
		if !a.cfg.Inbox.Admit(&batch.yielded) {
			entry.withheld = true
			return
		}
		err := ctx.Err()
		if err != nil {
			entry.err = err
			return
		}

		resources, err := a.callResources(call)
		if err != nil {
			entry.err = err
			return
		}

		for _, resource := range resources {
			if !a.cfg.Inbox.Admit(&batch.yielded) {
				entry.withheld = true
				return
			}
			err = permission.Authorize(ctx, a.cfg.Policy, a.cfg.BeforeToolCall, call.Name, resource, call.Arguments)
			if err != nil {
				entry.err = err
				return
			}
		}

		if !a.cfg.Inbox.Admit(&batch.yielded) {
			entry.withheld = true
			return
		}
		err = ctx.Err()
		if err != nil {
			entry.err = err
			return
		}

		entry.executed = true
		started := time.Now()
		defer func() { entry.duration = time.Since(started) }()
		var onOutput func(string)
		if a.cfg.OnToolOutput != nil {
			onOutput = func(text string) { a.cfg.OnToolOutput(call.ID, text) }
		}

		callContext := context.WithValue(ctx, toolCallIDKey{}, call.ID)
		entry.content, entry.err = a.cfg.Tools.RunStreaming(callContext, call.Name, call.Arguments, onOutput)
	}

	notifyFinished := func(i int) {
		entry := &batch.entries[i]
		if entry.executed && a.cfg.OnToolFinished != nil {
			a.cfg.OnToolFinished(entry.call.ID)
		}
	}

	runBatch := func(indices []int) {
		done := make(chan int, len(indices))
		for _, i := range indices {
			go func(i int) {
				runOne(i)
				done <- i
			}(i)
		}
		for range indices {
			notifyFinished(<-done)
		}
	}

	var concurrent []int
	for i := range batch.entries {
		entry := &batch.entries[i]
		if entry.err != nil {
			continue
		}
		if a.cfg.MaxToolCalls > 0 {
			if remaining <= 0 {
				entry.err = fmt.Errorf("tool-call budget reached (%d); report verified progress and remaining work", a.cfg.MaxToolCalls)
				continue
			}
			remaining--
		}
		if a.cfg.Tools.ModeOf(entry.call.Name) == Concurrent {
			concurrent = append(concurrent, i)
			continue
		}

		runBatch(concurrent)
		concurrent = nil
		runOne(i)
		notifyFinished(i)

		// A failed command may still change files. Treat it as a mutation barrier.
		if entry.executed {
			st.noteMutation()
		}
	}
	runBatch(concurrent)
}

// recentToolsCap bounds the report's tool evidence; full records stay in the archive.
const recentToolsCap = 24

// maxBatchResultBytes is the whole batch's model-facing output budget;
// each result gets an equal share.
const maxBatchResultBytes = 48 * 1024

func (a *Agent) recordToolBatch(ctx context.Context, st *runState, batch *toolBatch, finishReason string, history []llm.Message, newInstructions []string) []llm.Message {
	mutatingBefore := st.mutationCount
	var pictures []string
	var signature strings.Builder
	var diagnostics []string
	for i := range batch.entries {
		entry := &batch.entries[i]
		call := entry.call
		if entry.err == nil && !entry.withheld {
			if at := a.cfg.Tools.AttacherOf(call.Name); at != nil {
				paths, err := at.Attach(call.Arguments)
				switch {
				case err != nil:
					entry.err = fmt.Errorf("attach picture: %w", err)
				case len(paths) > 0 && len(pictures)+len(paths) > maxToolImagesPerStep:
					entry.err = fmt.Errorf("at most %d pictures can be attached in one step; this picture was not attached — re-read it in a later step", maxToolImagesPerStep)
				default:
					pictures = append(pictures, paths...)
				}
			}
		}

		var reporter EffectReporter
		if entry.executed && !entry.withheld {
			reporter = a.cfg.Tools.EffectReporterOf(call.Name)
		}
		var effectMutations int
		var effectPaths []string
		if reporter != nil {
			effectMutations, effectPaths = reporter.Effects(entry.content)
		}
		var changedPaths []string
		if entry.executed && !entry.withheld && entry.err == nil && a.callMutates(call) {
			args := parseToolArguments(call.Arguments)
			changedPaths = args.changedPaths()
		}
		for _, path := range effectPaths {
			if !slices.Contains(changedPaths, path) {
				changedPaths = append(changedPaths, path)
			}
		}

		if entry.executed && !entry.withheld && entry.err == nil && memoryTool(call.Name) {
			a.cfg.RecalledMemory.observe(call.Name, entry.content)
		}
		content := entry.content
		if entry.err != nil {
			if strings.TrimSpace(content) != "" {
				content += "\n"
			}
			content += "error: " + entry.err.Error()
		} else if !entry.withheld {
			if !st.observing {
				// Embedders may omit the workspace observer.
				if a.callMutates(call) {
					st.mutationCount++
					st.addPaths(changedPaths)
				}
			}
		}

		// A failed effect reporter may have changed files before it stopped.
		if reporter != nil && !st.observing {
			st.mutationCount += effectMutations
			st.addPaths(effectPaths)
		}
		if entry.withheld {
			content = "Not executed because new user input arrived. Reconsider this action using the updated instructions."
		}
		share := max(1, maxBatchResultBytes/len(batch.entries))
		if a.cfg.Outputs != nil {
			content = a.cfg.Outputs.Limit(content, share)
		} else {
			content = TruncateMiddle(content, share)
		}

		failed := entry.err != nil
		if !entry.withheld && (a.cfg.Tools.ModeOf(call.Name) == Concurrent || failed) {
			a.noteObservation(st, call.Name, call.Arguments, content)
		}
		fmt.Fprintf(&signature, "%s\x00%s\x00", callKey(call.Name, call.Arguments), content)
		status := toolResultStatus(*entry, finishReason)
		if entry.executed && !entry.withheld {
			a.report.ToolsExecuted++
		}
		a.report.RecentTools = append(a.report.RecentTools, ToolEvidence{CallID: call.ID, Name: call.Name, Status: status})
		if len(a.report.RecentTools) > recentToolsCap {
			a.report.RecentTools = a.report.RecentTools[len(a.report.RecentTools)-recentToolsCap:]
		}

		if !json.Valid(call.Arguments) || call.InputError != "" {
			diagnostics = append(diagnostics, content)
		} else {
			message := llm.Message{
				Role:         llm.RoleTool,
				ToolCallID:   call.ID,
				Content:      content,
				ToolFailed:   &failed,
				ToolStatus:   status,
				ChangedPaths: changedPaths,
			}
			if entry.executed && !failed && a.cfg.Catalog != nil {
				activator := a.cfg.Tools.CatalogActivatorOf(call.Name)
				if activator != nil {
					fingerprint, ok := activator.CatalogFingerprint(content)
					if ok {
						message.Harness = capabilityCatalogPrefix + fingerprint
					}
				}
			}
			history = append(history, message)
		}

		if a.cfg.OnResult != nil {
			a.cfg.OnResult(ToolResult{CallID: call.ID, Output: content, Failed: failed, Status: status, Duration: entry.duration})
		}
	}

	for _, diagnostic := range diagnostics {
		history = a.nudge(history, "tool_input", diagnostic)
	}
	for _, instructions := range newInstructions {
		history = a.runtimeNudge(history, "instructions", instructions, llm.RuntimeLoadedContext)
	}
	if !batch.yielded {
		st.trackSignature(signature.String())
	}
	if len(pictures) > 0 {
		// The tool result is already in history; the pictures ride the
		// next user turn because role:tool has no image parts on the
		// OpenAI wire format. The note says where they came from, so a
		// model does not mistake harness output for fresh user input.
		history = append(history, llm.Message{
			Role:    llm.RoleUser,
			Harness: "tool_images",
			Runtime: llm.RuntimeToolAttachments,
			Content: pictureNote(pictures),
			Images:  pictures,
		})
	}

	// A successful mutation is progress, even when calls repeat.
	if st.mutationCount > mutatingBefore {
		st.noteMutation()
	}
	return history
}

func toolResultStatus(entry toolExecution, finishReason string) string {
	call := entry.call
	failed := entry.err != nil
	status := "success"
	if entry.withheld {
		status = "skipped_for_input"
	}
	if failed {
		status = "execution_error"
		if !entry.executed {
			status = "rejected"
		}
		if errors.Is(entry.err, context.Canceled) || errors.Is(entry.err, context.DeadlineExceeded) {
			status = "cancelled"
		}
		if strings.HasPrefix(entry.err.Error(), "invalid_arguments:") {
			status = "invalid_arguments"
		}
	}
	if !json.Valid(call.Arguments) || call.InputError != "" {
		status = "invalid_json"
		if finishReason == "length" {
			status = "output_limit"
		}
		if call.InputError == "incomplete_stream" {
			status = "incomplete_stream"
		}
	}

	return status
}

// Keep refused calls in the transcript without letting malformed RawMessage
// bytes break persistence or the next backend request. Execution checks the
// original arguments; the paired error result explains this placeholder.
func recordableMessage(msg llm.Message) llm.Message {
	for i, call := range msg.ToolCalls {
		if !json.Valid(call.Arguments) || call.InputError != "" {
			msg.ToolCalls = append([]llm.ToolCall(nil), msg.ToolCalls...)
			for j := i; j < len(msg.ToolCalls); j++ {
				if !json.Valid(msg.ToolCalls[j].Arguments) || msg.ToolCalls[j].InputError != "" {
					msg.ToolCalls[j].RawArguments = string(msg.ToolCalls[j].Arguments)
					if msg.ToolCalls[j].InputError == "" {
						msg.ToolCalls[j].InputError = "invalid_json"
					}
					msg.ToolCalls[j].Arguments = nil
				}
			}
			break
		}
	}
	return msg
}

// maxToolImagesPerStep caps the pictures one assistant step may pull into
// the conversation. A model that reads a directory of screenshots would
// otherwise pay the vision-encoder cost for every one of them in a single
// turn, and the estimate used by the context meter deliberately
// undercounts that cost. Four is enough for a screenshot and its
// reference; more is usually the model losing track of what it asked for.
const maxToolImagesPerStep = 4

// pictureNote labels attached pictures as tool output. The model must not
// read them as a new instruction from the operator; the paths let it
// connect each picture to the read_file result it requested.
func pictureNote(paths []string) string {
	var b strings.Builder
	b.WriteString("Pictures returned by tools (tool output, not a new user request):\n")
	for _, p := range paths {
		fmt.Fprintf(&b, "- %s\n", p)
	}
	b.WriteString("Use what you see to continue the task.")
	return b.String()
}
