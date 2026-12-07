package agent

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/agent/runner"
	"github.com/keshon/gektor/internal/conversation"
	"github.com/keshon/gektor/internal/llm"
	"github.com/keshon/gektor/pkg/tui/components/transcript"
	"github.com/keshon/gektor/pkg/tui/screen"
)

// Frame pacing. Revealing a reply needs frames; a running spinner needs
// a tenth of a second; an idle session needs one tick to keep the clock
// honest. They are separate because the spinner must not spin up when
// the tick drops to a frame.
const (
	spinInterval = 100 * time.Millisecond
	idleTick     = time.Second
)

func tickInterval(revealing, busy bool) time.Duration {
	switch {
	case revealing:
		return revealFrame
	case busy:
		return spinInterval
	default:
		return idleTick
	}
}

const caretHalfPeriod = 500 * time.Millisecond

func caretTick() tea.Cmd {
	now := time.Now()
	next := now.Truncate(caretHalfPeriod).Add(caretHalfPeriod)
	return tea.Tick(next.Sub(now), func(at time.Time) tea.Msg { return caretTickMsg(at) })
}

func tick(revealing, busy bool) tea.Cmd {
	return tea.Tick(tickInterval(revealing, busy), func(t time.Time) tea.Msg {
		return tickMsg(t)
	})
}
func (m *Model) Update(msg tea.Msg) (next tea.Model, cmd tea.Cmd) {
	defer func() { cmd = tea.Batch(cmd, m.takeCommands()) }()
	defer m.syncSuggestions()
	defer m.syncFocus()
	defer m.syncComposerHeight()
	if m.hidden {
		switch msg.(type) {
		case mcpDoneMsg:
			m.mcpBusy = false
			return m, nil
		case sessionCopiedMsg, processListMsg, processStopMsg, processStoppedMsg, mcpActionMsg, inputQueueReturn, permissionTableMsg, clipboardMsg:
			return m, nil
		}
	}
	switch msg := msg.(type) {
	case sessionCopiedMsg:
		if msg.err == nil && currentPalette().Modern {
			return m, m.chrome.Notify(msg.label + " copied")
		}
		if m.chrome.DialogInfo().Kind == screen.NoDialog && m.sessions == nil && m.state != stAsk && m.state != stPermission {
			if msg.err != nil {
				m.chrome.Open("Cannot copy session", []string{msg.err.Error()})
			} else {
				m.chrome.Open(msg.label+" copied", []string{msg.text})
			}
		} else if msg.err != nil {
			m.appendBlock(errorBlock("Cannot copy session: " + msg.err.Error()))
		}
		return m, nil
	case processListMsg:
		if m.chrome.DialogInfo().Kind == screen.NoDialog && m.sessions == nil && m.state != stPermission && m.state != stAsk {
			m.openProcesses(msg.view)
		}
		return m, nil
	case processStopMsg:
		return m, m.stopProcess(msg)
	case processStoppedMsg:
		if msg.dialog != (screen.DialogID{}) && m.chrome.DialogID() == msg.dialog {
			if msg.err != nil {
				m.chrome.Open("Cannot stop background process / "+msg.id, []string{msg.err.Error()})
				m.rememberReturn(dialogReturn{processes: msg.view})
			} else {
				m.openProcesses(msg.view)
			}
		}
		return m, nil
	case mcpActionMsg:
		return m, m.handleMCPAction(msg)
	case inputQueueReturn:
		if m.chrome.DialogInfo().Kind == screen.NoDialog && m.state != stPermission && m.state != stAsk && m.sess == msg.queue.session && m.stateFile == msg.queue.stateFile {
			m.showInputQueue(msg.queue)
		}
		return m, nil
	case permissionTableMsg:
		if m.chrome.DialogInfo().Kind == screen.NoDialog && m.state != stPermission && m.state != stAsk {
			m.openPermissionTable(msg.view)
		}
		return m, nil
	case mcpDoneMsg:
		m.mcpBusy = false
		if msg.err != nil {
			m.chrome.Open("MCP / "+msg.id, []string{msg.err.Error()})
			m.rememberReturn(dialogReturn{mcp: true, id: msg.id})
		} else {
			m.openMCP()
		}
		return m, nil
	case childLoadedMsg:
		m.acceptChildHistory(msg)
		return m, nil
	case clipboardMsg:
		m.acceptClipboard(msg)
		return m, nil
	case tea.FocusMsg, tea.BlurMsg:
		return m, nil
	case sessionsLoadedMsg:
		m.acceptSessions(msg)
	case historySearchResult:
		m.showHistoryResults(msg)
		return m, nil
	case tea.WindowSizeMsg:
		m.width(msg)
		m.refreshInspector()
		return m, nil
	case caretTickMsg:
		// Terminal repaints can restart native blinking. Keep the phase on
		// its own clock and use a steady native caret while it is visible.
		m.caretHidden = time.Time(msg).UnixMilli()/caretHalfPeriod.Milliseconds()%2 != 0
		return m, caretTick()
	case spendView:
		m.spendView = msg
		return m, m.pollSpend(2 * time.Second)
	case tickMsg:
		// The clock runs only while a run is in flight (gates
		// included: a run blocked on input hasn't finished). Once
		// done, elapsed freezes instead of counting idle reading time.
		if m.state != stDone {
			m.elapsed = time.Since(m.started).Round(time.Second)
		}
		if m.busy() {
			// Gated separately from the tick: revealing drops the tick to
			// a frame, and a spinner advancing 60 times a second reads as
			// a glitch rather than activity.
			if m.lastSpin.IsZero() || time.Since(m.lastSpin) >= spinInterval {
				m.spinnerFrame = (m.spinnerFrame + 1) % len(activityFrames)
				m.lastSpin = time.Now()
				if m.prefillActive() && m.progress.Phase == "checkpoint" {
					m.refreshContent()
				}
			}
		} else {
			m.spinnerFrame = 0
		}
		return m, tick(m.revealLive(), m.busy())
	case liveFlushMsg:
		m.liveFlushPending = false
		m.revealLive()
		return m, nil
	case eventMsg:
		if m.state != stStopping || msg.Name == "child" || msg.Name == "tool_finished" || msg.Name == "tool_result" || msg.Name == "tool_output" || msg.Name == "user_input" || msg.Name == "outcome" || msg.Name == "usage" || msg.Name == "finding" {
			m.handleEvent(runner.Event(msg))
		}
		return m, waitEvents(m)
	case doneMsg:
		if m.state == stPermission {
			m.popOverlay()
			m.resetNote()
			m.gstage = gsPermit
		}
		m.gate = ""
		m.persistUsage()
		wasInterrupted := m.interrupted
		m.answer = msg.answer
		m.runErr = msg.err
		m.runFailedAt = time.Now()
		m.state = stDone
		if err := m.savePreferences(); err != nil {
			m.appendBlock(errorBlock("Cannot save session settings: " + err.Error()))
		}
		m.refreshSessions()
		// Partial live text is not an answer: discard it either way.
		m.resetLive()
		if m.interrupted {
			m.interrupted = false
			m.runErr = nil
			marker := "— interrupted —"
			m.appendBlock(markerBlock(marker))
		} else {
			if len(m.transcript.blocks) == 0 || m.transcript.blocks[len(m.transcript.blocks)-1].role != roleReceipt {
				m.appendBlock(markerBlock("— run finished —"))
			}
			if msg.err != nil {
				m.appendBlock(errorBlock(msg.err.Error() + "\n" + recoveryHint(msg.err, m.runFailedAt, m.runFailedAt)))
			}
		}
		if m.gateDraft != "" {
			m.input.SetValue(m.gateDraft)
			m.gateDraft = ""
		}
		m.fitInput()
		m.fitBottom()
		if m.runErr == nil && !wasInterrupted {
			return m, tea.Batch(m.advanceNextRuns(), waitEvents(m))
		}
		if notice := usageNotice(m.runErr); notice != "" {
			return m, tea.Batch(m.chrome.Notify(notice), waitEvents(m))
		}
		return m, waitEvents(m)
	case sessionTitleMsg:
		m.acceptSessionTitle(msg)
		return m, waitEvents(m)
	case tea.MouseMsg:
		return m.handleMouse(msg)
	case tea.KeyPressMsg:
		return m.handleKey(msg)
	default:
		switch m.activeInputOwner() {
		case focusDialog:
			return m, m.chrome.UpdateFormInput(msg)
		case focusNote:
			var cmd tea.Cmd
			m.note, cmd = m.note.Update(msg)
			return m, cmd
		case focusSessionRename:
			var cmd tea.Cmd
			m.sessions.rename, cmd = m.sessions.rename.Update(msg)
			return m, cmd
		case focusSearch:
			return m.updateSearchInput(msg)
		case focusInput:
			if pasted, ok := msg.(tea.PasteMsg); ok && m.state != stAsk && pastedImagePath(pasted.Content) != "" {
				return m, m.pasteImagePath(pasted.Content)
			}
			var cmd tea.Cmd
			m.input, cmd = m.input.Update(msg)
			m.fitInput()
			m.fitBottom()
			return m, cmd
		}
	}
	return m, nil
}
func (m *Model) width(msg tea.WindowSizeMsg) {
	m.scrollDrag = scrollDrag{}
	m.inspector.drag = scrollDrag{}
	if m.sessions != nil {
		m.sessions.drag = scrollDrag{}
	}
	m.termW, m.termH = msg.Width, msg.Height
	if !m.ready {
		m.transcript.Viewport = transcript.NewViewport(msg.Width, msg.Height)
		m.ready = true
	} else {
		m.transcript.Viewport.SetWidth(msg.Width)
	}
	// Cap the answer box like an input field, not a fullscreen editor.
	maxRows := msg.Height / 4
	if maxRows < 2 {
		maxRows = 2
	}
	if maxRows > 6 {
		maxRows = 6
	}
	m.input.MaxHeight = maxRows
	m.fitInput()
	m.fitBottom()
	m.input.SetWidth(max(m.transcript.Viewport.Width()-5, 1))
	m.note.SetWidth(max(m.transcript.Viewport.Width()-10, 1))
	if m.sessions != nil {
		m.sessions.filter.SetWidth(max(msg.Width-14, 1))
	}
	// Height follows the terminal too: without a refit here a resize
	// leaves a stale viewport height, clipping content by the delta.
	m.fitBottom()
	m.chrome.ResizeFormEditor()
	m.chrome.ScrollDialog(0)
	// Render (or re-render): blocks appended before the first resize
	// never reached the viewport, and reflow follows later resizes.
	m.refreshContent()
	if m.initialHistoryBlock != nil {
		row := m.transcript.PartOffset(*m.initialHistoryBlock)
		m.transcript.Follow = false
		m.transcript.Viewport.SetYOffset(row)
		m.initialHistoryBlock = nil
	}
}

// fitInput sizes the answer box to its content: one row for short
// answers, growing to MaxHeight, then scrolling internally.
func (m *Model) fitInput() {
	if m.ready {
		// DynamicHeight counts wrapped rows and clamps the scroll offset when
		// the composer grows, keeping earlier lines visible after a newline.
		m.input.SetWidth(max(m.mainWidth()-m.promptOffset()-5, 1))
		m.input.Placeholder = ""
		if currentPalette().Modern {
			m.input.Placeholder = "Ask anything…"
		}
		if m.state == stRunning {
			m.input.Placeholder = "Enter to steer" + screen.Separator() + "Tab for later"
		}
	}
}

// fitBottom resizes the viewport so transcript + status + bottom bar
// always fit the terminal exactly. Called on every state transition
// and every input keystroke, since the answer box grows as you type.
func (m *Model) fitBottom() {
	if !m.ready {
		return
	}
	defer m.refreshInspector()
	m.fitInput()
	oldWidth := m.transcript.Viewport.Width()
	m.fitColumns()
	m.note.SetWidth(max(m.transcript.Viewport.Width()-10, 1))
	if oldWidth != m.transcript.Viewport.Width() {
		m.refreshContent()
	}
	h := max(m.composerLayout().panel.Body.Height, 1)
	pinned := m.transcript.Follow && m.transcript.Viewport.AtBottom()
	contentWidth := m.transcript.Viewport.ContentWidth()
	m.transcript.Viewport.SetHeight(h)
	if m.transcript.Viewport.ContentWidth() != contentWidth {
		m.refreshContent()
	}
	if pinned {
		m.transcript.Viewport.GotoBottom()
	}
	m.gateVP.SetWidth(m.transcript.Viewport.Width())
	m.gateVP.SetHeight(h)
	if m.state == stPermission || m.state == stAsk {
		m.refreshGate()
	}
	if m.sessions != nil {
		width := m.searchGeometry().width - 4
		m.sessions.filter.SetWidth(max(width-lipgloss.Width(m.sessions.filter.Prompt)-1, 1))
		if m.sessions.mode == sessRename {
			m.sessions.rename.SetWidth(max(width-lipgloss.Width(m.sessions.rename.Prompt)-1, 1))
		}
	}
}

// scrollViewport forwards a scroll message (mouse or paging key) to
// the transcript and refreshes follow stickiness. Every state routes
// through it, so scroll never depends on which widget is focused.
func (m *Model) scrollViewport(msg tea.Msg) (tea.Model, tea.Cmd) {
	if !m.ready {
		return m, nil
	}
	return m, m.transcript.Update(msg)
}
func (m *Model) handleEvent(ev runner.Event) {
	m.beginTranscriptUpdate()
	defer m.endTranscriptUpdate()
	defer m.refreshInspector()
	wasPrefill := m.prefillActive()
	defer func() {
		if wasPrefill || m.prefillActive() {
			m.refreshContent()
		}
	}()
	switch ev.Name {
	case "child":
		m.acceptChildEvent(ev)
		return
	case "progress":
		m.progressStarted = time.Now()
		phase, _ := ev.Fields["phase"].(string)
		number := func(key string) int { n, _ := ev.Fields[key].(int); return int(n) }
		estimated, _ := ev.Fields["estimated"].(bool)
		m.progress = llm.Progress{Phase: phase, PromptTokens: number("prompt"), CompletionTokens: number("completion"), CachedTokens: number("cached"), ProcessedTokens: number("processed"), Estimated: estimated}
		m.progress.CacheKnown, _ = ev.Fields["cache_known"].(bool)
		m.progress.Subphase, _ = ev.Fields["subphase"].(string)
		m.progress.Detail, _ = ev.Fields["detail"].(string)
		m.progress.RetryReason, _ = ev.Fields["retry_reason"].(string)
		m.progress.RetryStatus = number("retry_status")
		m.progress.RetryDelayMS, _ = ev.Fields["retry_delay_ms"].(int64)
		transport, _ := ev.Fields["transport"].(string)
		if transport == llm.TransportHTTP || transport == llm.TransportWebSocket {
			m.usage.transport = transport
		}
		if phase == "reasoning" || phase == "generating" || phase == "tool_call" {
			m.usage.liveModel = true
			if m.firstToken.IsZero() {
				m.firstToken = time.Now()
			}
		}
		if m.progress.PromptTokens > 0 {
			m.tokens, m.tokensEst = m.progress.PromptTokens+m.progress.CompletionTokens, estimated
			m.usage.historical = false
			m.usage.source = "Active request"
			m.usage.at = time.Now()
		}
	case "backend":
		if name, _ := ev.Fields["model"].(string); name != "" {
			m.modelName = name
		}
		if limit, _ := ev.Fields["context_limit"].(int); limit > 0 {
			m.limit = limit
			m.contextWindow, _ = ev.Fields["context_window"].(int)
			m.contextEstimated, _ = ev.Fields["context_estimated"].(bool)
		}
	case "step":
		m.acceptStepEvent(ev)
	case "user_input":
		text, _ := ev.Fields["text"].(string)
		images, _ := ev.Fields["images"].([]string)
		m.appendBlock(markerBlock("Clarification added to current run"))
		m.appendBlock(userBlock(displayInputContent(text) + imageSuffix(images)))
		m.fitBottom()
	case "tool_output":
		text, _ := ev.Fields["text"].(string)
		callID, _ := ev.Fields["call_id"].(string)
		for i := len(m.transcript.blocks) - 1; i >= 0; i-- {
			b := &m.transcript.blocks[i]
			if b.role == roleTool && b.open && b.callID == callID {
				b.result += text
				m.refreshContent()
				break
			}
		}
	case "tool_finished":
		callID, _ := ev.Fields["call_id"].(string)
		for i := range m.transcript.blocks {
			b := &m.transcript.blocks[i]
			if b.role == roleTool && b.callID == callID {
				b.returned = true
			}
		}
		m.refreshContent()
	case "tool_result":
		text, _ := ev.Fields["text"].(string)
		callID, _ := ev.Fields["call_id"].(string)
		var status []bool
		if failed, ok := ev.Fields["failed"].(bool); ok {
			status = []bool{failed}
		}
		for i := range m.transcript.blocks {
			if m.transcript.blocks[i].callID == callID && m.transcript.blocks[i].role == roleTool {
				m.transcript.blocks[i].toolStatus, _ = ev.Fields["status"].(string)
			}
		}
		if !m.attachResult(callID, text, status...) {
			m.appendBlock(resultBlock(text))
		}
	case "finding":
		rule, _ := ev.Fields["rule"].(string)
		path, _ := ev.Fields["path"].(string)
		line, _ := ev.Fields["line"].(int)
		summary, _ := ev.Fields["summary"].(string)
		if rule != "" {
			m.appendBlock(findingBlock(rule, path, int(line), summary))
		}
	case "nudge":
		// Harness notices render as dim markers: same text the model
		// saw (provenance mark included), no decisions attached.
		if text, _ := ev.Fields["text"].(string); text != "" {
			m.appendBlock(contextBlock(llm.Message{Role: llm.RoleUser, Content: text}))
		}
	case "local_warning":
		if text, _ := ev.Fields["text"].(string); text != "" {
			m.appendBlock(errorBlock(text))
		}
	case "context":
		text, _ := ev.Fields["text"].(string)
		role, _ := ev.Fields["role"].(string)
		request, _ := ev.Fields["request"].(int)
		found := false
		for i := len(m.transcript.blocks) - 1; i >= 0; i-- {
			if m.transcript.blocks[i].contextText != "" && m.transcript.blocks[i].contextText == text {
				at := m.transcript.blocks[i].at
				m.transcript.blocks[i] = contextBlock(llm.Message{Role: llm.Role(role), Content: text, Request: int(request)})
				m.transcript.blocks[i].at = at
				found = true
				break
			}
		}
		if !found {
			m.appendBlock(contextBlock(llm.Message{Role: llm.Role(role), Content: text, Request: int(request)}))
		}
		m.refreshContent()
	case "prompt_budget":
		if report, ok := ev.Fields["report"].(llm.ContextReport); ok {
			m.usage.breakdown = report
		}
	case "usage":
		if p, ok := ev.Fields["prompt"].(int); ok && int(p) > 0 {
			completion, _ := ev.Fields["completion"].(int)
			m.tokens = int(p) + int(completion)
			m.tokensEst, _ = ev.Fields["estimated"].(bool)
			m.usage.source = "Last request context"
			if m.tokensEst {
				m.usage.source = "Last request estimate"
			}
			m.usage.at = time.Now()
			m.usage.thisRun = true
			m.usage.historical = false
			m.usage.liveModel = true
			m.usage.last = usageSnapshot{Tokens: m.tokens, Estimated: m.tokensEst, At: m.usage.at, Model: m.modelName}
		}
	case "_permission_preview":
		m.gatePreview, _ = ev.Fields["text"].(string)
	case "awaiting_input":
		m.acceptGateEvent(ev)
	case "input_answered":
		m.state = stRunning
		m.gatePreview = ""
		m.gate = ""
		m.input.SetValue(m.gateDraft)
		m.gateDraft = ""
		m.input.Focus()
		m.fitInput()
		m.fitBottom()
	case "result":
		if report, ok := ev.Fields["report"].(string); ok && report != "" {
			m.appendBlock(answerBlock(report))
		}
	case "outcome":
		m.acceptOutcomeEvent(ev)
	case "reasoning":
		m.usage.liveModel = true
		m.progress.Phase = "reasoning"
		// Streamed deliberation. Queued separately from the answer so the
		// THINK block fills while the model is still thinking, and is still
		// on screen when RESPONSE starts.
		if text, _ := ev.Fields["text"].(string); text != "" {
			m.liveThinkQueue += text
			if m.firstToken.IsZero() {
				m.firstToken = time.Now()
			}
			m.scheduleLiveFlush()
		}
	case "delta":
		m.usage.liveModel = true
		m.progress.Phase = "generating"
		// Coalesce only until the next frame; never simulate character typing.
		if text, _ := ev.Fields["text"].(string); text != "" && !m.liveCut {
			if m.firstToken.IsZero() {
				m.firstToken = time.Now()
			}
			m.liveQueue += text
			m.liveRunes += utf8.RuneCountInString(text)
			if m.liveRunes > liveMaxRunes {
				// Past the cap the buffer stops growing, so show the mark
				// now rather than leaving the reader with text that
				// silently stopped moving.
				m.liveCut = true
				m.live += m.liveQueue
				m.liveQueue = ""
				if r := []rune(m.live); len(r) > liveMaxRunes {
					m.live = string(r[:liveMaxRunes]) + "\n…(live truncated)"
				}
				m.refreshContent()
			}
			m.scheduleLiveFlush()
		}
	}
}

func (m *Model) acceptStepEvent(ev runner.Event) {
	m.usage.liveModel = true
	m.progress.Phase = "tools"
	m.steps++
	// The enforced step budget rides the event: the meter reads that limit,
	// never a second literal. Absent on old producers — keep ours.
	if ms, ok := ev.Fields["max_steps"].(int); ok && ms > 0 {
		m.maxSteps = int(ms)
	}
	// The live buffer belongs to this response: clear it first so
	// the authoritative blocks below never duplicate it. Queued text
	// counts as part of it — a step that omits the reply adopts
	// whatever arrived, revealed or not. A step with empty text but
	// a non-empty buffer adopts the buffer (backend streamed text it
	// then omitted); tool steps never adopt, calls are work.
	live := m.live + m.liveQueue
	m.resetLive()
	// Reasoning above its reply: the collapsed
	// think line introduces the answer it produced, causal order.
	// Tool calls render as cards below, whatever prompted them.
	reasoning, _ := ev.Fields["reasoning"].(string)
	text, _ := ev.Fields["text"].(string)
	if text == "" && live != "" {
		if calls, _ := ev.Fields["tool_calls"].([]any); len(calls) == 0 {
			text = live
		}
	}
	for _, b := range assistantBlocks(text, reasoning) {
		m.appendBlock(b)
	}

	if calls, _ := ev.Fields["tool_calls"].([]any); len(calls) > 0 {
		for _, c := range calls {
			call, _ := c.(map[string]any)
			name, _ := call["name"].(string)
			args, _ := call["args"].(string)
			id, _ := call["id"].(string)
			m.toolsUsed++
			m.appendBlock(toolCardBlock(id, name+" "+args))
		}
	}
}

func (m *Model) acceptGateEvent(ev runner.Event) {
	m.chrome.CloseHeader()
	kind, _ := ev.Fields["kind"].(string)
	prompt, _ := ev.Fields["prompt"].(string)
	m.gate = prompt
	m.gateVP = viewport.New(viewport.WithWidth(max(m.termW, 1)), viewport.WithHeight(max(m.transcript.Viewport.Height(), 1)))
	if m.sessions != nil {
		m.closeSessions()
	}
	if m.chrome.DialogInfo().Kind != screen.NoDialog {
		m.suspendDialog()
	}
	// The prompt lives in the transcript, not the bottom bar: the
	// bar has a fixed 1-line budget (2 with the answer box), so the
	// viewport math below always fits the terminal. A long question
	// stays readable by scrolling instead of pushing layout around.
	if prompt != "" {
		m.appendBlock(gateBlock(prompt))
	}
	if kind == string(agent.SuspendPermission) {
		m.state = stPermission
		m.gstage = gsPermit
		m.gateTool, _ = ev.Fields["tool"].(string)
		m.gateResource, _ = ev.Fields["resource"].(string)
		m.note.Blur()
		m.note.SetValue("")
		m.pushOverlay()
		m.openGatePopup()
	} else {
		m.state = stAsk
		m.gatePreview = ""
		m.gateDraft = m.input.Value()
		m.input.SetValue("")
		m.input.Focus()
		m.openGatePopup()
	}
	m.fitInput()
	m.fitBottom()
}

func (m *Model) acceptOutcomeEvent(ev runner.Event) {
	m.filesTouched = map[string]bool{}
	outcome, _ := ev.Fields["outcome"].(string)
	var files []string
	if values, ok := ev.Fields["files"].([]string); ok {
		for _, value := range values {
			if path := value; path != "" {
				files = append(files, path)
				m.filesTouched[path] = true
			}
		}
	}
	checks, _ := ev.Fields["verification"].(string)
	if checks == "" {
		checks = "no current command verdict"
	}
	resume, _ := ev.Fields["resume"].(string)
	fileList := strings.Join(files, ", ")
	if fileList == "" {
		fileList = "none observed"
	}
	text := fmt.Sprintf("outcome: %s\nfiles: %s\nchecks: %s", outcome, fileList, checks)
	facts := runReceipt{outcome: outcome, files: fileList, checks: checks, resume: resume}
	for _, field := range []string{"summary", "warnings", "open_todos"} {
		var values []string
		switch value := ev.Fields[field].(type) {
		case string:
			values = []string{value}
		case []string:
			values = value
		}
		if value := strings.Join(values, "\n"); value != "" {
			text += "\n" + field + ": " + value
			switch field {
			case "summary":
				facts.summary = value
			case "warnings":
				facts.warnings = value
			case "open_todos":
				facts.remaining = value
			}
		}
	}
	if resume != "" {
		text += "\nresume: gektor -tui -resume " + resume
	}
	var verification *conversation.VerificationReceipt
	if receipt, ok := ev.Fields["verification_receipt"].(*conversation.VerificationReceipt); ok && receipt != nil {
		copy := *receipt
		if receipt.ExitCode != nil {
			code := *receipt.ExitCode
			copy.ExitCode = &code
		}
		verification = &copy
	}
	m.appendBlock(block{role: roleReceipt, text: text, at: time.Now(), verification: verification, receipt: facts})
}
