package agent

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/keshon/gektor/internal/config"
	"github.com/keshon/gektor/pkg/tui/screen"
)

// command is one slash command.
//
// arg is what makes Enter mean something. Handing "/help" to the composer
// and waiting for a second Enter is right for "/max-steps" and wrong for
// "/help", and a flat list of names cannot tell them apart — so the popup
// had to treat every command as if it took an argument.
//
// immediate is the other thing a name cannot say about itself: whether it
// touches the run in progress. Queuing is right for anything the model is
// in the middle of, and wrong for the view toggles, the fact dialogs and
// /stop — a command you reach for mid-run, which then waits for the run it
// was meant to act on. The two are not the same list, and a command that
// takes an argument used to fall through to the queue by accident, because
// its second Enter no longer had a picker to run it.
type command struct {
	name      string
	arg       string   // placeholder after the name; empty means it runs bare
	choices   []string // fixed values, offered once the name is typed
	immediate bool     // runs during a run instead of queueing behind it
	summary   string
}

func (c command) reference() [2]string {
	if c.arg == "" {
		return [2]string{c.name, c.summary}
	}
	return [2]string{c.name + " " + c.arg, c.summary}
}

func (c command) takesArgument() bool { return c.arg != "" }

// commands is the single list of slash commands. Help, completion and
// execution all read it, so a command cannot exist in one and not another.
func commands() []command {
	return []command{
		{name: "/help", immediate: true, summary: "Open this help"},
		{name: "/sessions", immediate: true, summary: "Browse saved sessions"},
		{name: "/workflows", immediate: true, summary: "Open workflow canvas"},
		{name: "/mcp", immediate: true, summary: "Manage MCP servers"},
		{name: "/processes", immediate: true, summary: "Inspect and stop managed background processes"},
		{name: "/new", arg: "[task]", summary: "Start a fresh task; omit task for an empty session"},
		{name: "/mode", arg: "plan|act", choices: []string{"plan", "act"}, summary: "Preview changes or execute them"},
		{name: "/max-steps", arg: "N", summary: "Step budget (0 = no limit)"},
		{name: "/steering", arg: "on|off", choices: []string{"on", "off"}, immediate: true, summary: "Let new input withhold unstarted tools"},
		{name: "/details", immediate: true, summary: "Cycle collapsed, expanded and hidden thinking"},
		{name: "/sys", immediate: true, summary: "Toggle SYS messages"},
		{name: "/labels", immediate: true, summary: "Toggle labels"},
		{name: "/latest", immediate: true, summary: "Jump to latest"},
		{name: "/stop", immediate: true, summary: "Stop the running task"},
		{name: "/rename", arg: "[title]", summary: "Rename the current session"},
		{name: "/delete", summary: "Delete the current session"},
		{name: "/permissions", immediate: true, summary: "Show permission policy"},
		{name: "/model", immediate: true, summary: "Show model and backend"},
		{name: "/context", immediate: true, summary: "Show context usage"},
		{name: "/usage", immediate: true, summary: "Show session usage and budget"},
		{name: "/spend", immediate: true, summary: "Configure an API spend account and USD limit"},
		{name: "/spend-sync", immediate: true, summary: "Open API spend (alias for /spend)"},
		{name: "/budget", arg: "tokens|off", immediate: true, summary: "Set the session token budget"},
		{name: "/run", immediate: true, summary: "Show run stats"},
		{name: "/activity", immediate: true, summary: "Show run activity"},
		{name: "/about", immediate: true, summary: "About"},
		{name: "/memory", arg: "[search|save|undo]", immediate: true, summary: "Browse, search, or save global memory"},
		{name: "/history", arg: "[query]", immediate: true, summary: "Search saved sessions"},
		{name: "/theme", arg: "name", choices: config.ThemeNames(), immediate: true, summary: "Switch theme"},
		{name: "/settings", immediate: true, summary: "Open settings"},
		{name: "/profile", immediate: true, summary: "Switch launch profiles"},
		{name: "/tools", immediate: true, summary: "Inspect toolsets and executable preferences"},
		{name: "/status", immediate: true, summary: "Show current run facts"},
		{name: "/retry", summary: "Retry the last failed turn"},
		{name: "/compact", summary: "Shrink this session's history"},
		{name: "/quit", immediate: true, summary: "Quit"},
		{name: "/paste-image", immediate: true, summary: "Attach an image from the clipboard"},
		{name: "/detach", arg: "N", immediate: true, summary: "Remove a draft image by number"},
		{name: "/reference", arg: "[dir]", immediate: true, summary: "Show or grant read-only reference folders"},
	}
}

// lookupCommand finds a command by the name typed, or nil.
func lookupCommand(name string) *command {
	name = strings.ToLower(strings.TrimSpace(name))
	for _, c := range commands() {
		if c.name == name {
			found := c
			return &found
		}
	}
	return nil
}

// commandTakesArgument reports whether Enter should hand the command to the
// composer instead of running it. A command that takes nothing is ready the
// moment it is named, and asking for a second Enter on it is busywork.
func commandTakesArgument(value string) bool {
	name, _, _ := strings.Cut(value, " ")
	c := lookupCommand(name)
	return c != nil && c.takesArgument()
}

// runsImmediate reports whether a command acts on something other than the
// run in progress: the view, a fact dialog, the agent's own services. It
// reads the command's own declaration, so adding a command cannot leave it
// queueing by default unnoticed.
func runsImmediate(value string) bool {
	name, _, _ := strings.Cut(strings.TrimSpace(value), " ")
	c := lookupCommand(name)
	return c != nil && c.immediate
}

// runsOnEnter reports whether Enter runs this text where it stands.
//
// Two things say no. A command that still needs an argument is not ready. A
// ready command is not ready either if a run is in progress and it touches
// that run: the picker would otherwise run /compact against a state file the
// run is still writing, which is the mistake the queue exists to prevent.
func (m *Model) runsOnEnter(value string) bool {
	if commandTakesArgument(value) {
		return false
	}
	return !m.busy() || runsImmediate(value)
}

// Shared by help and command completion.
func commandReference() [][2]string {
	cmds := commands()
	out := make([][2]string, len(cmds))
	for i, c := range cmds {
		out[i] = c.reference()
	}
	return out
}

func (m *Model) confirmRestart(apply func(map[string]string) error) {
	if m.sess == nil {
		err := apply(nil)
		if err != nil {
			m.appendBlock(errorBlock(err.Error()))
		}
		return
	}
	m.openForm(screen.Form{
		Title: "Restart agent", Hint: "GEKTOR will restart to apply this. The conversation and draft are preserved.",
		ApplyLabel: "Restart", Destructive: true, StartOnCancel: true,
	}, apply)
}

func (m *Model) command(text string) (tea.Model, tea.Cmd) {
	name, arg, _ := strings.Cut(strings.TrimPrefix(text, "/"), " ")
	name = strings.ToLower(name)
	m.input.Push(text)
	switch strings.ToLower(name) {
	case "workflows":
		return m, m.request(screen.Navigate{Screen: "workflow", Action: strings.TrimSpace(arg)})
	case "mcp":
		action, id, _ := strings.Cut(strings.TrimSpace(arg), " ")
		if action == "" {
			m.openMCP()
			return m, nil
		}
		return m, m.handleMCPAction(mcpActionMsg{action, id})
	case "paste-image":
		return m, m.pasteClipboard(true)
	case "detach":
		m.detachImage(arg)
		return m, nil
	case "memory":
		action, request, _ := strings.Cut(strings.TrimSpace(arg), " ")
		if action == "save" {
			first, literal, _ := strings.Cut(strings.TrimSpace(request), " ")
			if first == "--literal" {
				m.saveLiteralMemory(literal)
				return m, nil
			}
			if !m.memoryIdle() {
				return m, nil
			}
			request = memoryText(request)
			if request == "" {
				m.appendBlock(errorBlock("Usage: /memory save <what to remember>"))
				return m, nil
			}
			m.input.SetValue("Use memory_save to save one concise fact from this conversation. Tell me exactly what you saved. My request: " + request)
			return m.followUp()
		}
		m.memoryCommand(arg)
		return m, nil
	case "reference":
		m.referenceCommand(arg)
		return m, nil
	case "history":
		m.openHistorySearch(strings.TrimSpace(arg), "")
		return m, nil
	case "q", "quit":
		return m.requestQuit()
	case "help":
		m.openHelp()
		return m, nil
	case "new":
		task := strings.TrimSpace(arg)
		if m.usesSessionProfile() {
			clean, images, err := splitAttachments(m.ws, task)
			if err != nil {
				m.appendBlock(errorBlock(err.Error()))
				return m, nil
			}
			return m, m.request(NewSessionWithDefault{Task: clean, TaskImages: images, Session: RetainedSession{Drafts: m.relaunchDrafts(), KeepAct: !m.plan}})
		}
		if task == "" {
			m.newTask()
			return m, m.input.Focus()
		}
		clean, images, err := splitAttachments(m.ws, task)
		if err != nil {
			m.appendBlock(errorBlock(err.Error()))
			return m, nil
		}
		m.newTask()
		if err := m.startFreshPrompt(clean, task, images); err != nil {
			m.appendBlock(errorBlock("cannot start: " + err.Error()))
			return m, nil
		}
		return m, nil
	case "status":
		m.appendBlock(markerBlock(strings.Join(m.statusLines(), "\n")))
		return m, nil
	case "max-steps":
		return m.commandStepLimit(arg)
	case "steering":
		value := strings.ToLower(strings.TrimSpace(arg))
		if value != "on" && value != "off" {
			m.appendBlock(errorBlock("Usage: /steering on|off"))
			return m, nil
		}
		previous := m.steering
		m.steering = value == "on"
		if err := m.saveHarness(); err != nil {
			m.steering = previous
			m.appendBlock(errorBlock(err.Error()))
			return m, nil
		}
		if m.sess != nil {
			m.sess.SetSteering(m.steering)
		}
		return m, nil
	case "details":
		return m.toggleThinking()
	case "sys":
		if err := m.changeAppearance(func(a *config.Appearance) { a.HideSystem = !a.HideSystem }); err != nil {
			m.chrome.Open("Appearance", []string{err.Error()})
		}
		return m, nil
	case "labels":
		if err := m.changeAppearance(func(a *config.Appearance) { a.HideLabels = !a.HideLabels }); err != nil {
			m.chrome.Open("Appearance", []string{err.Error()})
			return m, nil
		}
		state := "shown"
		if m.hideLabels {
			state = "hidden"
		}
		m.appendBlock(markerBlock("Labels: " + state))
		return m, nil
	case "latest":
		m.transcript.Viewport.GotoBottom()
		m.transcript.Follow = true
		return m, nil
	case "stop":
		if m.state != stRunning {
			m.appendBlock(markerBlock("nothing running"))
			return m, nil
		}
		m.interrupted = true
		m.cancel()
		m.state = stStopping
		m.appendBlock(markerBlock("Stopping run..."))
		m.fitBottom()
		return m, nil
	case "processes":
		m.openProcesses(screen.TableID{})
		return m, nil
	case "rename":
		m.renameActive()
		return m, nil
	case "delete":
		m.deleteActive()
		return m, nil
	case "permissions":
		m.openPermissions()
		return m, nil
	case "model":
		transport := "Request / response"
		if m.streaming {
			transport = "Streaming"
		}
		m.chrome.Open("Model", []string{
			"Model: " + nonEmpty(m.modelName),
			"Backend: " + nonEmpty(m.backendKind),
			"Endpoint: " + nonEmpty(m.backendURL),
			"Transport: " + transport,
			fmt.Sprintf("Context window: %d tokens", m.limit),
			fmt.Sprintf("Response budget: %d tokens", m.responseCap),
		})
		return m, nil
	case "context":
		return m.commandContext()
	case "usage":
		m.openUsage()
		return m, nil
	case "budget":
		m.setUsageBudget(arg)
		return m, nil
	case "run":
		rows := []string{m.stepLine(), "Elapsed: " + formatElapsed(m.elapsed)}
		if !m.firstToken.IsZero() {
			rows = append(rows, "First token: "+formatElapsed(m.firstToken.Sub(m.started)))
		}
		rows = append(rows, fmt.Sprintf("Tools: %d   Files: %d", m.toolsUsed, len(m.filesTouched)))
		m.chrome.Open("Run", rows)
		return m, nil
	case "activity":
		rows := []string{"State: " + m.statusWord(), "Elapsed: " + formatElapsed(m.elapsed), m.stepLine()}
		if m.runErr != nil {
			rows = append(rows, "Error: "+m.runErr.Error())
			if m.retryRun != nil {
				rows = append(rows, recoveryHint(m.runErr, m.runFailedAt, time.Now()))
			}
		}
		if m.busy() {
			rows = append(rows, "Use /stop to stop the run.")
		}
		m.chrome.Open("Activity", rows)
		return m, nil
	case "about":
		return m, m.request(screen.ApplicationCommand{Command: "about"})
	case "theme":
		return m, m.request(screen.ApplicationCommand{Command: "/theme " + arg})
	case "tools":
		return m, m.request(screen.ApplicationCommand{Command: "tools"})
	case "settings":
		return m, m.request(screen.ApplicationCommand{Command: "settings"})
	case "profile":
		return m, m.request(screen.ApplicationCommand{Command: "launch-profiles"})
	case "spend", "spend-sync":
		return m, m.request(screen.ApplicationCommand{Command: "/" + name})
	case "mode":
		return m.commandMode(arg)
	case "retry":
		if m.runErr == nil || m.retryRun == nil {
			m.appendBlock(markerBlock("nothing to retry: last run did not fail"))
			return m, nil
		}
		m.appendBlock(markerBlock("— retrying —"))
		m.retryRun()
		return m, nil
	case "sessions":
		m.openSessions()
		return m, nil
	case "compact":
		return m.compactNow()
	default:
		m.appendBlock(errorBlock("unknown command " + text + " (try /help)"))
		return m, nil
	}
}

func (m *Model) commandStepLimit(arg string) (tea.Model, tea.Cmd) {
	n, err := strconv.Atoi(strings.TrimSpace(arg))
	if err != nil || n < 0 {
		m.appendBlock(errorBlock("Usage: /max-steps N (0 = no limit)"))
		return m, nil
	}
	m.confirmRestart(func(_ map[string]string) error {
		previous := m.maxStepsOverride
		previousSession := m.sess
		if n == 0 {
			n = noStepLimit
		}

		m.maxStepsOverride = n
		if m.sess != nil {
			sess, err := m.newSession(m.activeSessionTitle(), m.stateFile, nil)
			if err != nil {
				m.maxStepsOverride = previous
				m.appendBlock(errorBlock(err.Error()))
				return nil
			}
			m.sess = sess
		}
		err := m.saveHarness()
		if err != nil {
			m.maxStepsOverride = previous
			m.sess = previousSession
			m.appendBlock(errorBlock(err.Error()))
			return nil
		}

		m.appendBlock(markerBlock("Max steps: " + m.stepBudget()))

		return nil
	})
	return m, nil
}

func (m *Model) commandMode(arg string) (tea.Model, tea.Cmd) {
	mode := strings.ToLower(strings.TrimSpace(arg))
	if mode == "" {
		m.appendBlock(markerBlock("Mode: " + m.modeName() + screen.Separator() + "/mode plan previews changes" + screen.Separator() + "/mode act executes them"))
		return m, nil
	}
	if mode != "plan" && mode != "act" {
		m.appendBlock(errorBlock("Choose /mode plan or /mode act."))
		return m, nil
	}
	if (mode == "plan") == m.plan {
		if err := m.saveDefaultMode(); err != nil {
			m.appendBlock(errorBlock(err.Error()))
			return m, nil
		}
		m.appendBlock(markerBlock("Mode: " + m.modeName()))
		return m, nil
	}
	// The system prompt and tool set do not change with the mode, only
	// what the loop refuses and which stance turn it appends, so the
	// rebuild below cannot cost the backend its cached prefix. An idle
	// switch is free and needs no confirmation; one that would replace a
	// session mid-run keeps the existing destructive prompt.

	if m.state == stRunning {
		m.confirmRestart(func(_ map[string]string) error {
			err := m.applyMode(mode)
			if err != nil {
				m.appendBlock(errorBlock(err.Error()))
			}
			return nil
		})
		return m, nil
	}
	err := m.applyMode(mode)
	if err != nil {
		m.appendBlock(errorBlock(err.Error()))
	}
	return m, nil
}

func (m *Model) commandContext() (tea.Model, tea.Cmd) {
	rows := []string{"Context: " + strings.Replace(m.meter(), "ctx ", "", 1), "Source: " + nonEmpty(m.usage.source)}
	if report := m.usage.breakdown; report.EstimatedTokens > 0 {
		rows = append(rows, fmt.Sprintf("Request estimate: ~%d tokens", report.EstimatedTokens))
		for _, section := range report.Sections {
			if section.EstimatedTokens > 0 {
				rows = append(rows, fmt.Sprintf("  %s: ~%d", section.Name, section.EstimatedTokens))
			}
		}
		rows = append(rows, "Largest tool schemas (estimates):")
		for _, tool := range report.Tools[:min(5, len(report.Tools))] {
			rows = append(rows, fmt.Sprintf("  %s: ~%d", tool.Name, tool.EstimatedTokens))
		}
		if report.BackendTokens > 0 {
			kind := "measured"
			if report.BackendEstimated {
				kind = "estimated"
			}
			rows = append(rows, fmt.Sprintf("Backend prompt: %d (%s); cached: %d (still occupies context)", report.BackendTokens, kind, report.CachedTokens))
		}
	}
	if !m.usage.at.IsZero() {
		rows = append(rows, "Measured: "+m.usage.at.Format("15:04:05"))
	}
	if m.usage.last.Tokens > 0 {
		kind := "reported"
		if m.usage.last.Estimated {
			kind = "estimated"
		}
		rows = append(rows, fmt.Sprintf("Last request: %s tokens (%s)", kTokens(m.usage.last.Tokens), kind))
		rows = append(rows, "Request time: "+m.usage.last.At.Format("Jan 2 15:04:05"))
	}
	if m.usage.source == "Saved history estimate" {
		rows = append(rows, "Estimate excludes tool schemas and images.")
	}
	rows = append(rows, "/compact is available for coding task history.")
	m.chrome.Open("Context usage", rows)
	return m, nil
}

func (m *Model) applyMode(mode string) error {
	previous := m.plan
	nextSession := m.sess
	m.plan = mode == "plan"

	if m.sess != nil {
		sess, err := m.newSession(m.activeSessionTitle(), m.stateFile, nil)
		if err != nil {
			m.plan = previous
			return err
		}
		nextSession = sess
	}

	err := m.saveMode()
	if err != nil {
		m.plan = previous
		return err
	}

	err = m.saveDefaultMode()
	if err != nil {
		m.plan = previous
		if m.stateFile != "" {
			// Keep the original persistence error; restoring the previous mode is best effort.
			_ = writeSavedMode(m.stateFile, previous)
		}
		return err
	}

	m.sess = nextSession
	m.appendBlock(markerBlock("Mode: " + m.modeName()))
	return nil
}

func (m *Model) referenceCommand(arg string) {
	ws := m.baseEnv.WS
	if ws == nil {
		m.chrome.Open("Read-only references", []string{"No workspace is open."})
		return
	}
	directory := strings.Trim(strings.TrimSpace(arg), `"`)
	if directory != "" {
		if m.state != stDone {
			m.chrome.Open("Read-only references", []string{"Wait for the current turn to finish before adding a folder."})
			return
		}
		err := ws.AddSessionReference(directory)
		if err != nil {
			m.chrome.Open("Read-only references", []string{err.Error()})
			return
		}
	}
	dirs := ws.ReferenceDirectories()
	if len(dirs) == 0 {
		dirs = []string{"Use /reference followed by an absolute directory. Repeat for more folders."}
	}
	m.chrome.Open("Read-only references", dirs)
}
