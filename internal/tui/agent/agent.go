// Package agent implements the Agent TUI screen and owns its conversation,
// execution, session browser, and input state. New constructs the screen;
// the application shell supplies shared controls and owns message routing.
package agent

import (
	"context"
	"fmt"
	"github.com/keshon/gektor/internal/inbox"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"charm.land/bubbles/v2/textinput"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/agent/runner"
	"github.com/keshon/gektor/internal/app"
	"github.com/keshon/gektor/internal/config"
	"github.com/keshon/gektor/internal/conversation"
	"github.com/keshon/gektor/internal/llm"
	"github.com/keshon/gektor/internal/mcpmanager"
	"github.com/keshon/gektor/internal/permission"
	"github.com/keshon/gektor/internal/prompts"
	"github.com/keshon/gektor/internal/roles"
	"github.com/keshon/gektor/internal/spend"
	"github.com/keshon/gektor/internal/tui/settings"
	"github.com/keshon/gektor/internal/userdirs"
	"github.com/keshon/gektor/internal/workspace"
	"github.com/keshon/gektor/pkg/tui/components/completion"
	"github.com/keshon/gektor/pkg/tui/components/composer"
	"github.com/keshon/gektor/pkg/tui/components/gate"
	"github.com/keshon/gektor/pkg/tui/screen"
)

type runState int

const (
	stRunning runState = iota
	stPermission
	stAsk
	stDone
	stStopping
)

// Step-budget sentinels. The loop reads a non-positive MaxSteps as "use the
// default", so an unlimited run is a large number rather than zero.
const (
	noStepLimit    = -1
	unlimitedSteps = config.UnlimitedSteps
)

type eventMsg runner.Event

type doneMsg struct {
	answer string
	err    error
}

type tickMsg time.Time
type caretTickMsg time.Time

type liveFlushMsg struct{}

// Model owns the conversation, composer, inspector, and Agent execution.
// Shared menu and overlay models are supplied by the application shell.
type Model struct {
	returnDialogs                              map[screen.DialogID]dialogReturn
	queueDialogs                               map[screen.DialogID]*inputQueue
	processDialog, permissionDialog, mcpDialog screen.DialogID
	blockDialog                                screen.DialogID
	memories                                   memoryView
	historyResults                             historySearchResult

	processTable, permissionTable screen.TableID
	form                          pendingForm

	hidden           bool
	shutdown         context.CancelFunc
	workerMu         sync.Mutex // serializes worker admission with Close
	workers          sync.WaitGroup
	closed           bool
	requests         []tea.Msg
	chrome           *screen.Controls
	steering         bool
	inspector        toolInspector
	liveFlushPending bool
	progress         llm.Progress
	identityUser     string
	identityName     string
	application      *settings.Application
	// config is the service set this launch was composed with. It is the
	// only route to the profile, so a nil value means "not configurable"
	// rather than "defaulted".
	config      *app.PreparedProfile
	seedHistory []llm.Message

	nextRuns            []inbox.QueuedInput
	nextRunID           uint64
	nextRunsAfterDialog bool

	transcript         transcriptState
	input              composer.Model
	suggestions        completion.State
	gatePopup          gate.State
	suspendedInputEdit *inputQueueEdit
	draftImages        []string
	clipboardBusy      bool
	attachmentEpoch    uint64
	progressStarted    time.Time
	gateDraft          string
	events             chan runner.Event
	hub                *runner.GateHub
	cancel             context.CancelFunc
	// base spawns one context per run: an interrupted run's cancelled
	// context must never leak into the next turn.
	base  context.Context
	sess  *runner.Session
	state runState
	gate  string
	steps int
	// maxSteps is the run's step budget for the meter: the loop default,
	// since the Interactive role never overrides it. Display only — the
	// loop enforces its own copy.
	maxSteps int
	// maxStepsOverride is the user's /max-steps setting: noStepLimit for
	// none, 0 for the configured default, N > 0 for N steps.
	maxStepsOverride int
	// baseEnv is the launch environment before the slash-command
	// overrides; sessionEnv layers those on per session.
	mcp                 *mcpmanager.Manager
	mcpBusy             bool
	mcpTable            screen.TableID
	baseEnv             roles.Env
	started             time.Time
	elapsed             time.Duration
	spinnerFrame        int
	caretHidden         bool
	ready               bool
	initialHistoryBlock *int
	answer              string
	runErr              error
	runFailedAt         time.Time
	styles              styles
	quit                bool
	// interrupted marks a run stopped by esc rather than completion;
	// its doneMsg renders neutrally instead of as an error.
	interrupted bool
	// stateFile locates the saved transcript for follow-ups.
	stateFile    string
	sessionTitle string
	titleJob     *sessionTitleJob
	// ws resolves @file paths against the workspace, escape-checked
	// like every file tool path. Stored, not rebuilt per turn.
	ws *workspace.Workspace
	// newSession builds a session for a fresh task (first run and
	// /new). Follow-ups reuse the running session via Resume.
	newSession func(task, stateFile string, images []string) (*runner.Session, error)
	// retryRun restarts the last turn on the update loop, taking fresh service
	// snapshots before starting workers. Set by startRun, gated by runErr.
	retryRun func()
	// send queues run completion after prior harness events. New binds it
	// before any worker starts; workers never access the UI model.
	send func(tea.Msg)
	// termW/termH are the last reported terminal dimensions, kept so
	// state transitions can resize the viewport to fit the bottom bar.
	termW int
	termH int
	// tokens is the current prompt measurement or saved-history estimate; limit is the
	// context window from Env. Together they drive the status meter.
	// limit is display only and never overridden: the window is the server's
	// to report, so the harness does not get to pretend otherwise.
	tokens           int
	limit            int
	contextWindow    int
	contextEstimated bool
	// tokensEst marks estimated numbers (streaming backends that report
	// no usage block); the meter prefixes "~" so estimates never pose
	// as measurements.
	tokensEst    bool
	usage        usageState
	sessionUsage *llm.SessionUsage
	spendMeter   *spend.Meter
	spendView    spendView

	// live is the streamed reply already revealed to the transcript;
	// liveQueue holds deltas received but not yet revealed, so a reply
	// appears a few characters at a time instead of landing in whatever
	// chunks the backend happened to send. liveRunes counts live plus
	// liveQueue so the cap is checked in constant time per delta.
	live      string
	liveQueue string
	liveCut   bool
	liveRunes int
	// liveThink and liveThinkQueue mirror the pair above for streamed
	// deliberation. Keeping them apart is what makes the turn read as
	// THINK then RESPONSE: the reasoning block fills first and stays
	// visible while the answer streams underneath it. One merged buffer
	// would interleave them, and reasoning arriving at the end would blank
	// the answer to make room.
	liveThink      string
	liveThinkQueue string
	// lastSpin gates the braille spinner. The tick drops to a frame
	// while a reply reveals, and the spinner must not spin up with it.
	lastSpin time.Time
	// firstToken stamps the first streamed chunk of the run: time to
	// first word beside elapsed time. Zero until streaming starts;
	// cleared with live at every turn boundary.
	firstToken time.Time
	// toolsUsed counts tool calls this run; filesTouched collects
	// observed changed paths. They reset with the step counter in startRun.
	toolsUsed    int
	filesTouched map[string]bool
	overlays     []overlayFrame
	gstage       gateStage
	gateTool     string
	gateResource string
	gatePreview  string
	note         textinput.Model
	approvals    permission.Approvals
	// scrollDrag tracks a scrollbar thumb grab: active while the pointer
	// is held on the bar, grab is the pointer's row inside the thumb so
	// the thumb follows without jumping, moved marks real motion so a
	// press-and-release without motion still counts as a click.
	scrollDrag      scrollDrag
	sessions        *sessionsState
	sessionsRoot    string
	savedSessions   []sessionEntry
	sessionsLoading bool
	// View-menu display filters. They hide transcript rows, never model
	// history: a hidden block is still sent, stored and re-rendered the
	// moment the filter is turned off. All choices are global preferences.
	hideSYS       bool
	hideLabels    bool
	hideNames     bool
	hideTools     bool
	hideThinking  bool
	toolNamesOnly bool

	sessionIndex    map[string]cachedSession
	sessionRevision uint64
	pendingCommands []tea.Cmd
	drafts          Drafts
	plan            bool

	gateVP viewport.Model
	// Status facts snapshotted from cfg at construction for /status:
	// backend/workspace identity and budgets the run was given.
	backendKind   string
	accountLabel  string
	backendURL    string
	responseCap   int
	streaming     bool
	modelName     string
	wsRoot        string
	mcpCount      int
	policyRules   int
	policyDetails []permission.Rule
}

// Config wires one Agent screen. Env carries the full harness (client,
// workspace, tools, policy, budgets); gate behavior comes from the TUI,
// so Env.Gate is overridden, never read.
type Config struct {
	Controls *screen.Controls // Shell-owned controls; nil creates screen-local controls.
	MCP      *mcpmanager.Manager
	// SessionsRoot is the saved-session library; empty uses the prepared profile
	// directory, or the shared session directory when no profile is supplied.
	SessionsRoot     string
	SessionDirectory string
	Application      *settings.Application
	PreparedProfile  *app.PreparedProfile
	SeedHistory      []llm.Message
	MatchMessage     *int
	InitialDraft     string
	InitialImages    []string
	Drafts           Drafts
	BackendURL       string
	AccountLabel     string
	Plan             bool
	History          []llm.Message
	Fork             bool // History seeds a new turn instead of recovering a paused run.
	ResumeAnswer     string

	Env           roles.Env
	Task          string
	StateFile     string
	Verify        func(ctx context.Context) (output string, err error)
	VerifyCommand string
	// Images attaches pictures to the opening task (-image with
	// -tui); follow-up turns attach their own @paths per turn.
	Images []string
	// AuditPath, when set, appends permission decisions as JSONL.
	AuditPath string
}

// New constructs the Agent screen and restores its conversation and draft.
// The caller owns the launch context, shared controls, and terminal runtime.
func New(ctx context.Context, cfg Config) (model *Model, err error) {
	uiCtx, shutdown := context.WithCancel(ctx)
	m := newModel(uiCtx, cfg)
	m.shutdown = shutdown
	defer func() {
		if err != nil {
			m.Close()
		}
	}()

	if cfg.SessionDirectory != "" {
		if info, err := os.Stat(cfg.SessionDirectory); err != nil || !info.IsDir() {
			return nil, fmt.Errorf("cannot open session directory %s", cfg.SessionDirectory)
		}

		m.stateFile = filepath.Join(cfg.SessionDirectory, conversation.SnapshotFile)
		m.sessionTitle = conversation.ReadSessionTitle(cfg.SessionDirectory)
	}

	events := m.events
	m.send = func(msg tea.Msg) {
		select {
		case events <- runner.Event{Name: "_ui", Fields: map[string]any{"message": msg}}:
		case <-uiCtx.Done():
		}
	}

	switch {
	case len(cfg.History) > 0:
		task := cfg.Task
		if strings.TrimSpace(task) == "" {
			task = prompts.Resume
		}

		sess, err := m.newSession(task, m.stateFile, cfg.Images)
		if err != nil {
			return nil, err
		}

		m.sess = sess
		m.transcript.blocks = append(m.transcript.blocks, renderHistory(cfg.History)...)
		if snapshot, err := conversation.Load(m.stateFile); err == nil {
			m.appendSavedRun(snapshot)
		}

		m.restoreContext(cfg.History)
		m.startRun(func(runCtx context.Context) (string, error) {
			if cfg.Fork {
				return sess.Continue(runCtx, cfg.History, task, cfg.Images...)
			}

			return sess.Resume(runCtx, cfg.History, task, cfg.Images...)
		})
	case strings.TrimSpace(cfg.Task) != "":
		if err := m.startInitial(cfg.Task, cfg.Images); err != nil {
			return nil, err
		}
	default:
		m.state = stDone
		m.stateFile = ""
		m.appendBlock(markerBlock("New task" + screen.Separator() + "type a task to begin\n/mode plan previews changes" + screen.Separator() + "/mode act executes them\n@path attaches workspace files or images"))
		m.input.Focus()
	}

	if len(cfg.SeedHistory) > 0 || cfg.SessionDirectory != "" {
		if cfg.SessionDirectory != "" {
			m.stateFile = filepath.Join(cfg.SessionDirectory, conversation.SnapshotFile)
		}

		blocks, boundary := renderHistoryAt(cfg.SeedHistory)
		m.transcript.blocks = blocks
		if cfg.MatchMessage != nil && len(blocks) > 0 {
			target := historyMatchBlock(blocks, boundary, *cfg.MatchMessage)
			m.initialHistoryBlock = &target
		}
		if snapshot, err := conversation.Load(m.stateFile); err == nil {
			m.appendSavedRun(snapshot)
		}

		m.restoreContext(cfg.SeedHistory)
		m.refreshContent()
	}

	if cfg.SessionDirectory != "" {
		m.stateFile = filepath.Join(cfg.SessionDirectory, conversation.SnapshotFile)
	}

	m.input.SetValue(cfg.InitialDraft)
	m.draftImages = append([]string(nil), cfg.InitialImages...)
	m.drafts = cfg.Drafts
	if _, ok := m.drafts[m.stateFile]; ok {
		m.restoreDraft()
	}

	m.fitInput()
	m.fitBottom()
	if err := m.savePreferences(); err != nil {
		return nil, err
	}

	return m, nil
}

func (m *Model) Init() tea.Cmd {
	return tea.Batch(waitEvents(m), tick(false, m.busy()), caretTick(), m.pollSpend(0), m.takeCommands())
}

// Close cancels screen operations and joins their cleanup before borrowed
// services may be released. It also rejects commands that have not started yet.
func (m *Model) Close() {
	m.workerMu.Lock()
	m.closed = true
	m.workerMu.Unlock()

	// Event delivery must unblock before waiting for final outcome publication.
	if m.shutdown != nil {
		m.shutdown()
	}
	if m.cancel != nil {
		m.cancel()
	}
	m.cancelSessionTitle()
	m.workers.Wait()
}

func (m *Model) beginWork() bool {
	m.workerMu.Lock()
	defer m.workerMu.Unlock()
	if m.closed {
		return false
	}
	m.workers.Add(1)
	return true
}

// Background commands may be discarded by Bubble Tea during shutdown. Admit
// their work only when invoked, so Close never waits for an unstarted command.
func (m *Model) workerCommand(work tea.Cmd) tea.Cmd {
	return func() tea.Msg {
		if !m.beginWork() {
			return nil
		}
		defer m.workers.Done()
		return work()
	}
}

// Finish persists local preferences and returns the completed run.
func (m *Model) Finish(quit bool) (string, error) {
	if err := m.savePreferences(); err != nil {
		return "", err
	}
	if quit || m.quit {
		return "", nil
	}
	return m.answer, m.runErr
}

// newModel assembles the terminal state and its production session factory.
func newModel(uiCtx context.Context, cfg Config) *Model {
	eventsCh := make(chan runner.Event, 256)
	hub := runner.NewGateHub(func(name string, fields map[string]any) {
		select {
		case eventsCh <- gateEvent(name, fields):
		case <-uiCtx.Done():
		}
	})
	// startRun replaces this with the cancel for the run it derives from
	// base. It exists so m.cancel is never nil: the gate and quit paths
	// call it, and a TUI sitting idle has not started a run yet.
	_, cancel := context.WithCancel(uiCtx)
	controls := cfg.Controls
	if controls == nil {
		controls = &screen.Controls{}
	}

	m := &Model{
		chrome:           controls,
		identityName:     cfg.Env.IdentityName,
		identityUser:     cfg.Env.UserName,
		events:           eventsCh,
		hub:              hub,
		cancel:           cancel,
		base:             uiCtx,
		started:          time.Now(),
		styles:           defaultStyles(),
		limit:            cfg.Env.ContextLimit,
		contextWindow:    cfg.Env.ContextWindow,
		contextEstimated: cfg.Env.ContextEstimated,
		maxSteps:         envMaxSteps(cfg.Env),
		transcript:       newTranscript(),
		plan:             cfg.Plan,

		stateFile: cfg.StateFile,
		note:      newNote(),
		// Status facts come from cfg once: the TUI never re-reads Env.
		backendKind:  cfg.Env.BackendKind,
		accountLabel: cfg.AccountLabel,
		backendURL:   safeEndpoint(cfg.BackendURL),
		responseCap:  cfg.Env.MaxTokens,
		streaming:    cfg.Env.Stream,
		modelName:    cfg.Env.Model,
		ws:           cfg.Env.WS,
		wsRoot:       wsRootOf(cfg.Env.WS),
		mcpCount:     len(cfg.Env.MCPTools),
		policyRules:  len(cfg.Env.Policy.Rules),
	}
	if cfg.Env.MaxSteps == unlimitedSteps {
		m.maxStepsOverride = noStepLimit
	}

	m.application = cfg.Application
	m.config = cfg.PreparedProfile
	m.sessionsRoot = cfg.SessionsRoot
	if m.sessionsRoot == "" && cfg.Application != nil && cfg.PreparedProfile != nil {
		m.sessionsRoot = cfg.PreparedProfile.Directory
	}

	if m.sessionsRoot == "" {
		m.sessionsRoot = userdirs.Sessions()
	}

	m.refreshSessions()
	m.input = newInput()

	env := cfg.Env
	env.HistoryRoot = m.sessionsRoot
	env.Gate = permission.LogGate(cfg.AuditPath, "tui", m.contextGate(hub, cfg.Env.WS))
	m.baseEnv = env
	m.mcp = cfg.MCP
	if cfg.Application != nil {
		m.ApplyHistoryAppearance(cfg.Application.Preferences.Appearance)
		m.steering = cfg.Application.Preferences.Harness.Steering
	} else {
		m.ApplyHistoryAppearance(config.Appearance{})
		m.steering = true
	}

	m.newSession = func(task, stateFile string, images []string) (*runner.Session, error) {
		return runner.New(runner.Config{
			Env:           m.sessionEnv(),
			Task:          task,
			Plan:          m.plan,
			StateFile:     stateFile,
			Verify:        cfg.Verify,
			VerifyCommand: cfg.VerifyCommand,
			Images:        images,
			Answer:        hub.Suspender(),
			ResumeAnswer:  cfg.ResumeAnswer,
			Events:        sessionEventQueue{ctx: uiCtx, queue: eventsCh},
		})
	}

	if client, ok := cfg.Env.Client.(interface{ SpendMeter() *spend.Meter }); ok {
		m.spendMeter = client.SpendMeter()
	}
	for _, rule := range cfg.Env.Policy.Rules {
		m.policyDetails = append(m.policyDetails, rule)
	}

	m.seedHistory = cfg.SeedHistory

	return m
}

func gateEvent(name string, fields map[string]any) runner.Event {
	prompt, _ := fields["prompt"].(string)
	tool, _ := fields["tool"].(string)
	resource, _ := fields["resource"].(string)
	return runner.Event{Name: name, Fields: map[string]any{
		"kind": fields["kind"], "prompt": prompt, "tool": tool, "resource": resource,
	}}
}

// envMaxSteps mirrors the loop default: Env.MaxSteps set by -max-steps,
// otherwise the agent default. Display only — like the other status
// facts it is snapshotted once; the live meter follows max_steps events.
func envMaxSteps(env roles.Env) int {
	if env.MaxSteps > 0 {
		return env.MaxSteps
	}
	return agent.DefaultMaxSteps
}

func (m *Model) sessionEnv() roles.Env {
	env := m.baseEnv
	switch {
	case m.maxStepsOverride == noStepLimit:
		env.MaxSteps = unlimitedSteps
	case m.maxStepsOverride > 0:
		env.MaxSteps = m.maxStepsOverride
	}
	return env
}

// stepBudget renders the enforced step ceiling for display. "no limit" is a
// setting rather than a number: printing the sentinel would read as a real
// budget, and printing zero would read as a finished one.
func (m *Model) stepBudget() string {
	if m.maxStepsOverride == noStepLimit {
		return "∞"
	}
	if m.maxStepsOverride > 0 {
		return strconv.Itoa(m.maxStepsOverride)
	}
	if m.maxSteps == unlimitedSteps {
		return "∞"
	}
	return strconv.Itoa(m.maxSteps)
}

// stepLine is the one phrasing of "steps so far / steps allowed", shared by
// every place that reports run facts.
func (m *Model) stepLine() string {
	return "Steps: " + strconv.Itoa(m.steps) + "/" + m.stepBudget()
}

func waitEvents(m *Model) tea.Cmd {
	return func() tea.Msg {
		var stopped <-chan struct{}
		if m.base != nil {
			stopped = m.base.Done()
		}
		var ev runner.Event
		select {
		case value, ok := <-m.events:
			if !ok {
				return nil
			}
			ev = value
		case <-stopped:
			return nil
		}
		if ev.Name == "_ui" {
			return ev.Fields["message"]
		}
		return eventMsg(ev)
	}
}
