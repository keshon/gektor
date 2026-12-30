package agent

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/keshon/gektor/internal/llm"
	"github.com/keshon/gektor/internal/prompts"
)

// run requests a response, executes its tools and persists history until
// the model answers, the operator cancels or the step limit is reached.
func (a *Agent) run(ctx context.Context, history []llm.Message) (answer string, runErr error) {
	if client, ok := a.cfg.Client.(llm.RunScopedClient); ok {
		var closeRun func()
		ctx, closeRun = client.BeginRun(ctx)
		defer closeRun()
	}
	// Derive both deadlines from the enriched context: tools execute on workCtx,
	// so enriching only the hard-deadline context loses vision/output metadata.
	if a.cfg.Outputs != nil {
		ctx = a.cfg.Outputs.Context(ctx)
	}
	if a.cfg.ToolContext != nil {
		ctx = a.cfg.ToolContext(ctx)
	}
	ctx, workCtx, cancelBudget := runBudget(ctx, a.cfg.RunTimeout)
	defer cancelBudget()
	a.resetReport()
	err := a.validateWiring()
	if err != nil {
		return "", err
	}
	err = a.restoreSelections(workCtx)
	if err != nil {
		return "", err
	}
	var st runState
	history, runStart := a.startRun(history)
	defer func() {
		answer, runErr = a.finalizeRun(ctx, workCtx, &st, history, runStart, answer, runErr)
	}()
	history, err = a.prepareRun(ctx, workCtx, &st, history)
	if err != nil {
		return "", err
	}

	toolBudgetNotice := false
	partialRateLimits := 0
	formatRetried := false
	formatPending := false
	for a.report.Steps < a.cfg.MaxSteps {
		step := a.report.Steps
		if err := workCtx.Err(); err != nil {
			return "", err
		}
		inputs := a.cfg.Inbox.Take(false)
		if len(inputs) > 0 {
			formatPending = false
		}
		history = a.acceptInputs(history, inputs, &st)
		history = a.acceptNotifications(ctx, history)
		history = a.withCapabilityInstructions(history)
		history = a.withRecalledMemory(history)
		toolBudgetReached := a.cfg.MaxToolCalls > 0 && a.toolCallsUsed() >= a.cfg.MaxToolCalls
		if toolBudgetReached && !toolBudgetNotice {
			history = a.nudge(history, "tool_call_limit", "Tool-call budget reached. Report verified findings and any remaining work.")
			toolBudgetNotice = true
		}
		req := a.modelRequest(history)
		if toolBudgetReached || formatPending {
			req.Tools = nil
		}
		estimate := llm.EstimatePromptTokens(req)
		if step == 0 && a.snapshot.PromptSample != nil && a.snapshot.PromptSample.Measured > 0 {
			previous := a.snapshot.PromptSample
			projected := req
			projected.Messages = llm.ModelMessages(req.Messages)
			diff := comparePrompt(previous, samplePrompt(projected))
			if !diff.SystemChanged && !diff.ToolsChanged && diff.FirstChangedMessage == 0 {
				st.lastPromptTokens, st.lastPromptEstimate = previous.Measured, previous.Estimate
			}
		}
		promptTokens := st.projectPrompt(estimate)
		if a.maybeCompact(workCtx, &history, llm.Usage{PromptTokens: promptTokens}, &st) {
			st.lastPromptEstimate = 0
			history = a.withDirective(history)
			history = a.withCapabilityInstructions(history)
			history = a.withRecalledMemory(history)
			req = a.modelRequest(history)
			if toolBudgetReached || formatPending {
				req.Tools = nil
			}
			estimate = llm.EstimatePromptTokens(req)
			promptTokens = estimate
			a.saveState(history)
		}
		if st.compactErr != nil {
			return "", fmt.Errorf("compaction failed; previous context retained: %w", st.compactErr)
		}
		req.MaxTokens = a.effectiveMaxTokens(promptTokens)
		st.lastPromptEstimate = estimate
		a.report.Steps = step + 1
		resp, err := a.chat(workCtx, req, step == 0)
		if err != nil {
			if partial := hasPartialOutput(resp.Message); partial {
				history = a.recordPartialResponse(workCtx, &st, step, err, resp, history)
				partialRateLimits++
				if a.report.Steps < a.cfg.MaxSteps {
					continued, waitErr := waitForPartialRateLimit(workCtx, req, err, partialRateLimits)
					if waitErr != nil {
						return "", waitErr
					}
					if continued {
						continue // send the saved checkpoint, not the interrupted request
					}
				}
				return "", fmt.Errorf("step %d: incomplete response retained: %w", step, err)
			}
			history, err = a.handleChatError(workCtx, &st, step, err, history)
			if err != nil {
				return "", err
			}
			continue
		}
		partialRateLimits = 0
		st.overflowRetried = false
		resp, leakedText := a.recoverLeakedCalls(resp, step)
		if formatPending && len(resp.Message.ToolCalls) > 0 {
			return "", fmt.Errorf("unexpected tool call during JSON format correction")
		}
		formatPending = false
		resp.Message.FinishReason = resp.FinishReason
		message := recordableMessage(resp.Message)
		if a.cfg.OnStep != nil {
			a.cfg.OnStep(step, message)
		}
		if a.cfg.OnUsage != nil {
			a.cfg.OnUsage(step, resp.Usage)
		}
		history = append(history, message)
		if resp.Usage.PromptTokens > 0 {
			st.lastPromptTokens = resp.Usage.PromptTokens
		} else {
			st.lastPromptTokens = estimate
		}
		a.report.LastPromptTokens = st.lastPromptTokens
		a.saveState(history)

		if len(resp.Message.ToolCalls) == 0 {
			canCorrect := !formatRetried && !leakedText && resp.FinishReason != "length" && a.report.Steps < a.cfg.MaxSteps
			if canCorrect && fencedJSONOnlyReply(history) && a.cfg.Inbox.Len() == 0 {
				formatRetried = true
				formatPending = true
				history = a.nudge(history, "json_format", "Reissue your answer as raw JSON only. Preserve the facts. Do not include Markdown, notes or tool calls.")
				a.saveState(history)
				continue
			}
			out := a.handleFinish(&st, resp, leakedText, history)
			history = out.history
			if out.done {
				if out.err == nil {
					var pending bool
					history, pending = a.acceptCompletion(workCtx, history, &st)
					if err := workCtx.Err(); err != nil {
						return "", err
					}
					if pending {
						continue
					}
				}
				return out.answer, out.err
			}
			a.saveState(history)
			continue
		}
		toolCtx := context.WithValue(workCtx, userRequestKey{}, req.UserRequest)
		history = a.executeToolCalls(toolCtx, &st, step, resp.FinishReason, resp.Message.ToolCalls, history)
		if remaining := a.cfg.MaxSteps - step - 1; remaining == 2 {
			history = a.nudge(history, "step_limit", "2 model steps remain in this run, including the final answer. Finish the task or report concrete progress and remaining work.")
		}
		a.saveState(history)
		if a.cfg.Inbox.Len() > 0 {
			continue
		}
		if st.repeatCount >= maxRepeatedSteps && a.report.Steps < a.cfg.MaxSteps {
			from := step - st.repeatCount + 1
			a.report.Warnings = append(a.report.Warnings, fmt.Sprintf(
				"steps %d-%d issued identical tool calls; answered without tools", from, step))
			out := a.forceAnswer(workCtx, &st, step, history, from)
			history = out.history
			if out.err == nil {
				// The tool-free answer is also an in-flight model request.
				// It must observe the same completion boundary as normal answers.
				var pending bool
				history, pending = a.acceptCompletion(workCtx, history, &st)
				if err := workCtx.Err(); err != nil {
					return "", err
				}
				if pending {
					continue
				}
			}
			return out.answer, out.err
		}
	}

	// The deferred finalizer owns report.Mutations and report.MutatedPaths
	// for every exit path.
	return "", fmt.Errorf("%w (%d) without finishing", ErrMaxSteps, a.cfg.MaxSteps)
}

func waitForPartialRateLimit(ctx context.Context, req llm.ChatRequest, cause error, consecutive int) (bool, error) {
	api, ok := llm.AsAPIError(cause)
	if !ok || api.Status != http.StatusTooManyRequests || !api.Retryable() {
		return false, nil
	}
	policy := llm.DefaultRetryPolicy()
	const maxContinuations = 2
	if consecutive > maxContinuations || api.RetryAfter > policy.MaxDelay {
		return false, nil
	}

	backoff := policy.Initial * time.Duration(1<<(consecutive-1))
	wait := max(api.RetryAfter, backoff)
	if req.OnProgress != nil {
		progress := llm.RetryProgress(cause)
		progress.RetryDelayMS = wait.Milliseconds()
		progress.Detail = fmt.Sprintf("provider cooldown: continuing from the saved checkpoint in %s", wait)
		req.OnProgress(progress)
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case <-timer.C:
		return true, nil
	}
}

// hasPartialOutput reports whether a failed call still produced content
// worth recording: shown reasoning, text or an admitted call.
func hasPartialOutput(msg llm.Message) bool {
	return len(msg.ToolCalls) > 0 || msg.Content != "" || msg.Reasoning != ""
}

// recordPartialResponse retains an interrupted generation instead of
// discarding it: calls are marked incomplete so they can never execute,
// and the model hears why no result follows them.
func (a *Agent) recordPartialResponse(ctx context.Context, st *runState, step int, chatErr error, resp llm.ChatResponse, history []llm.Message) []llm.Message {
	for i := range resp.Message.ToolCalls {
		resp.Message.ToolCalls[i].InputError = "incomplete_stream"
	}
	resp.Message.FinishReason = resp.FinishReason
	message := recordableMessage(resp.Message)
	if a.cfg.OnStep != nil {
		a.cfg.OnStep(step, message)
	}
	history = append(history, message)
	if len(resp.Message.ToolCalls) > 0 {
		history = a.executeToolCalls(ctx, st, step, "incomplete_stream", resp.Message.ToolCalls, history)
	} else {
		notice := "Generation stream was interrupted; the preceding answer is incomplete. No tool call from that interrupted response was executed."
		if api, ok := llm.AsAPIError(chatErr); ok && api.Status == http.StatusTooManyRequests {
			notice = "The provider rate-limited a response after generation started. Partial output was preserved; no tool call from it was executed."
		}
		history = a.nudge(history, "incomplete_stream", notice)
	}
	a.saveState(history)
	return history
}

// acceptCompletion keeps accepted work even when no model steps remain.
// Notifications take precedence so the inbox stays open until the next turn.
func (a *Agent) acceptCompletion(ctx context.Context, history []llm.Message, st *runState) ([]llm.Message, bool) {
	if next := a.acceptNotifications(ctx, history); len(next) > len(history) {
		a.report.Final = ""
		a.saveState(next)
		return next, true
	}
	if a.cfg.CompletionResults != nil {
		if pending := a.cfg.Inbox.Take(false); len(pending) > 0 {
			a.report.Final = ""
			return a.acceptInputs(history, pending, st), true
		}
		results := a.cfg.CompletionResults(ctx)
		if len(results) > 0 {
			a.report.Final = ""
			for _, text := range results {
				history = a.nudge(history, "delegated_work", text)
			}
			a.saveState(history)
			return history, true
		}
	}
	if pending := a.cfg.Inbox.Take(true); len(pending) > 0 {
		a.report.Final = ""
		return a.acceptInputs(history, pending, st), true
	}
	return history, false
}

func (a *Agent) acceptNotifications(ctx context.Context, history []llm.Message) []llm.Message {
	if a.cfg.Notifications == nil {
		return history
	}
	for _, note := range a.cfg.Notifications.Notifications(ctx) {
		if a.cfg.Outputs != nil {
			note = a.cfg.Outputs.Limit(note, 8192)
		}
		history = a.nudge(history, "background", note)
	}
	return history
}

func (a *Agent) handleChatError(ctx context.Context, st *runState, step int, err error, history []llm.Message) ([]llm.Message, error) {
	if !llm.IsOverflow(err) {
		return history, fmt.Errorf("step %d: chat: %w", step, err)
	}
	if st.overflowRetried {
		return history, fmt.Errorf("step %d: context overflow persists after compaction — /compact the session, shorten the task, or use a larger-context model: %w", step, err)
	}
	shrunk := false
	hasExchange := false
	for _, message := range history {
		if message.Role == llm.RoleAssistant || message.Role == llm.RoleTool {
			hasExchange = true
			break
		}
	}
	if hasExchange {
		// Caches drop only when history actually shrank: the
		// refusal texts cite content that must really be gone.
		if next := a.compactRecent(history, true); compactionChanged(history, next) {
			a.captureHistory(history)
			next, compactErr := a.prepareCompaction(ctx, history, next, a.compactInputBudget())
			if compactErr != nil {
				return history, fmt.Errorf("overflow recovery compaction failed; original archive and context retained: %w", compactErr)
			}
			a.compactContext(history, next)
			history = next
			st.lastPromptEstimate = 0
			history = a.withDirective(history)
			shrunk = true
		}
		a.saveState(history)
	} else {
		// Nothing to compact: a fresh run's history is the system
		// prompt and the task, and dropping either would lose the
		// instructions. The overflow may be synthetic (an injected
		// probe) or a backend that rejects the request for another
		// reason; retry once and fail fast if it recurs, which is
		// what st.overflowRetried guards against.
		shrunk = true
	}
	if !shrunk {
		return history, fmt.Errorf("step %d: context overflow persists after compaction — /compact the session, shorten the task, or use a larger-context model: %w", step, err)
	}
	st.overflowRetried = true
	notice := prompts.OverflowRecovered
	if !hasExchange {
		notice = "The backend reported context overflow before any completed exchanges. There is no earlier conversation to compact. Retrying once with the original instructions; a repeated overflow will stop the run."
	}
	history = a.nudge(history, NudgeOverflow, notice)
	a.saveState(history)
	return history, nil
}

func (a *Agent) recoverLeakedCalls(resp llm.ChatResponse, step int) (llm.ChatResponse, bool) {
	var leakedText bool
	if len(resp.Message.ToolCalls) == 0 && resp.FinishReason != "length" {
		known := a.knownTools()
		var recovered []llm.LeakedCall
		var cleaned string
		recovered, cleaned, leakedText = llm.ExtractLeakedCalls(resp.Message.Content, known)
		for i, rc := range recovered {
			resp.Message.ToolCalls = append(resp.Message.ToolCalls, llm.ToolCall{
				ID:        llm.LeakCallID(step, i),
				Name:      rc.Name,
				Arguments: rc.Arguments,
			})
		}
		resp.Message.Content = cleaned
	}
	return resp, leakedText
}

// chat runs one model turn: streaming when configured and supported,
// otherwise ChatWithRetry. The stream is retried unary only while nothing
// has been shown yet, since a partial stream cannot be resumed.
func (a *Agent) chat(ctx context.Context, req llm.ChatRequest, turnStart bool) (response llm.ChatResponse, callErr error) {
	a.requests++
	for i := range req.Messages {
		m := &req.Messages[i]
		if m.Harness != "" && m.Request == 0 {
			m.Request = a.requests
			if a.cfg.OnContext != nil && m.Runtime != llm.RuntimeRecalledMemory {
				a.cfg.OnContext(*m)
			}
		}
	}
	a.captureHistory(req.Messages)
	a.recordInspection(req)
	req.Messages = llm.ModelMessages(req.Messages)
	a.requestIdentity(&req)
	breakdown := llm.AnalyzeContext(req, a.cfg.SystemSections)
	breakdown.Request = a.requests
	sample := samplePrompt(req)
	sample.Request, sample.Estimate = a.requests, breakdown.EstimatedTokens
	prefix := comparePrompt(a.snapshot.PromptSample, sample)
	prefix.TurnStart = turnStart
	prefix.MaxOutputTokens = req.MaxTokens
	a.snapshot.PromptSample = &sample
	a.saveSnapshot()
	a.report.Prompt = breakdown
	if a.cfg.OnPrompt != nil {
		a.cfg.OnPrompt(breakdown)
	}
	defer func() {
		a.report.Usage.PromptTokens += response.Usage.PromptTokens
		a.report.Usage.CompletionTokens += response.Usage.CompletionTokens
		a.report.Usage.CachedTokens += response.Usage.CachedTokens
		a.report.Usage.Estimated = a.report.Usage.Estimated || response.Usage.Estimated
		if response.Usage.PromptTokens > 0 {
			breakdown.BackendTokens, breakdown.CachedTokens, breakdown.BackendEstimated = response.Usage.PromptTokens, response.Usage.CachedTokens, response.Usage.Estimated
			a.report.Prompt = breakdown
			if a.cfg.OnPrompt != nil {
				a.cfg.OnPrompt(breakdown)
			}
		}
	}()
	req.Temperature = a.cfg.Temperature
	started := time.Now()
	attempt := 0
	transport := ""
	req.OnProgress = func(p llm.Progress) {
		if p.Subphase == "sending" {
			attempt++
			transport = p.Transport
		}
		if p.RetryReason != "" && p.Transport == "" {
			p.Transport = transport
		}
		p.Request, p.Attempt = a.requests, attempt
		if p.Phase == "prefill" && p.Detail == "" && memoryPrefixChange(prefix, req.Messages) {
			p.Detail = "Memory changed"
		}
		if a.cfg.OnProgress != nil {
			a.cfg.OnProgress(p)
		}
	}
	defer func() {
		outcome := "completed"
		if callErr != nil {
			outcome = "failed"
		}
		var timeout net.Error
		if errors.Is(callErr, context.DeadlineExceeded) || (errors.As(callErr, &timeout) && timeout.Timeout()) {
			outcome = "timeout"
		}
		if errors.Is(ctx.Err(), context.Canceled) {
			outcome = "cancelled"
		}
		usage := response.Usage
		if callErr == nil && !usage.Estimated {
			sample.Measured = usage.PromptTokens
		}
		req.OnProgress(llm.Progress{
			Phase: "request_done", DurationMS: time.Since(started).Milliseconds(), Outcome: outcome,
			Prefix: &prefix, Transport: transport, PromptTokens: usage.PromptTokens,
			CachedTokens: usage.CachedTokens, CacheKnown: usage.CacheReadKnown || usage.CachedTokens > 0,
			Estimated: usage.Estimated,
		})
	}()
	progress := llm.Progress{Phase: "waiting", PromptTokens: llm.EstimatePromptTokens(req), Estimated: true}
	var streamFailure error
	if req.OnProgress != nil {
		req.OnProgress(progress)
	}
	if a.cfg.Stream {
		if s, ok := a.cfg.Client.(llm.Streamer); ok {
			shown := false
			onReasoning := func(r string) {
				// Reasoning counts as shown. It reaches the screen too,
				// so a stream that dies after thinking but before
				// answering would otherwise be retried into a duplicate
				// THINK block.
				shown = true
				if a.cfg.OnReasoning != nil {
					a.cfg.OnReasoning(r)
				}
			}
			onContent := func(d string) {
				shown = true
				if a.cfg.OnDelta != nil {
					a.cfg.OnDelta(d)
				}
			}
			resp, err := llm.MeasureCall(ctx, func() (llm.ChatResponse, error) {
				return s.Stream(ctx, req, onReasoning, onContent)
			})
			hasOutput := shown || resp.Message.Content != "" || resp.Message.Reasoning != "" || len(resp.Message.ToolCalls) > 0
			switch {
			case err == nil:
				return resp, nil
			case errors.Is(err, llm.ErrStreamUnsupported):
				// Fall through to the unary path.
			case !hasOutput && (errors.Is(err, llm.ErrIncompleteStream) || llm.IsRetryableTransport(err)):
				// Nothing reached the screen, so a unary retry is safe.
				streamFailure = err
			case !hasOutput && isRetryableAPI(err):
				return llm.RetryChat(ctx, a.cfg.Client, req, llm.DefaultRetryPolicy(), err)
			default:
				return resp, err
			}
		}
	}
	if req.OnProgress != nil {
		progress.Phase = "unary"
		if streamFailure != nil {
			retry := llm.RetryProgress(streamFailure)
			progress.RetryReason, progress.RetryCode, progress.RetryStatus = retry.RetryReason, retry.RetryCode, retry.RetryStatus
		}
		req.OnProgress(progress)
	}
	return llm.ChatWithRetry(ctx, a.cfg.Client, req, llm.DefaultRetryPolicy())
}

func isRetryableAPI(err error) bool {
	apiErr, ok := llm.AsAPIError(err)
	return ok && apiErr.Retryable()
}
