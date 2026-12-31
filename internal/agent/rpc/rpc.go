// Package rpc adapts prepared run sessions to the stdio RPC protocol.
package rpc

// The stdio JSON-RPC server behind -serve reads requests on
// stdin, event lines plus id-responses on stdout. The protocol is
// documented in docs/reference/rpc.md; the shape below is the whole of it.
//
// One run and one gate may be active at a time. Overlapping requests return
// protocol errors; EOF drains a running task or cancels an unanswered gate.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/agent/runner"
	"github.com/keshon/gektor/internal/conversation"
	"github.com/keshon/gektor/internal/events"
	"github.com/keshon/gektor/internal/permission"
)

// Config carries one prepared launch. Each request copies the complete run config.
type Config struct {
	Run            runner.Config
	Steering       func(*bool) (bool, error)
	Manage         func(context.Context, string, json.RawMessage) (any, error)
	Sessions       string
	Permission     func(agent.Suspender) permission.Gate
	Workflow       func(context.Context, string, json.RawMessage, permission.Gate, func(string, map[string]any)) (any, error)
	WorkflowSchema func(context.Context, json.RawMessage) (json.RawMessage, error)
	ValidateDraft  func(json.RawMessage) (any, error)
}

type request struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
}

type runParams struct {
	SessionID string `json:"session_id"`
	Task      string `json:"task"`

	Images []string `json:"images,omitempty"`
}

type respondParams struct {
	RunID  string `json:"run_id"`
	Answer string `json:"answer"`
}

// Serve runs the request loop until stdin closes. out carries events
// and id-responses, never human-readable diagnostics.
func Serve(ctx context.Context, d Config, in io.Reader, out io.Writer) error {
	if d.Run.Env.Client == nil || d.Run.Env.WS == nil || d.Sessions == "" {
		return fmt.Errorf("stdio RPC requires a prepared environment and task directory")
	}

	var wmu sync.Mutex
	write := func(v any) {
		data, err := json.Marshal(v)
		if err != nil {
			return
		}

		wmu.Lock()
		defer wmu.Unlock()

		fmt.Fprintf(out, "%s\n", data)
		if f, ok := out.(interface{ Sync() error }); ok {
			_ = f.Sync()
		}
	}
	respond := func(id json.RawMessage, result any, err error) {
		if id == nil {
			id = json.RawMessage("null")
		}

		// Struct, not a map: key order on the wire is id first, stable
		// for readers and log greppers alike.
		rec := struct {
			ID     json.RawMessage `json:"id"`
			Result any             `json:"result,omitempty"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error,omitempty"`
		}{ID: id}
		if err != nil {
			rec.Error = &struct {
				Message string `json:"message"`
			}{Message: err.Error()}
		} else {
			rec.Result = result
		}

		write(rec)
	}

	emitter := events.New(&lockedWriter{mu: &wmu, w: out})
	hub := runner.NewGateHub(func(name string, fields map[string]any) {
		emitter.Emit(name, fields)
	})

	var runMu sync.Mutex
	var active *activeRun
	var wg sync.WaitGroup
	current := func() *activeRun {
		runMu.Lock()
		defer runMu.Unlock()
		return active
	}

	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 1024*1024), 16*1024*1024)
	lines := make(chan []byte)
	go func() {
		defer close(lines)

		for sc.Scan() {
			line := append([]byte(nil), sc.Bytes()...)

			select {
			case lines <- line:
			case <-ctx.Done():
				return
			}
		}
	}()
	if closer, ok := in.(io.Closer); ok {
		defer closer.Close()
	}

	editor := d.Run.Env.NewMemoryEditor()
	inputClosed := false
readLoop:
	for {
		var line []byte

		select {
		case <-ctx.Done():
			break readLoop
		case value, ok := <-lines:
			if !ok {
				inputClosed = true
				break readLoop
			}

			line = value
		}

		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}

		var req request
		if err := json.Unmarshal(line, &req); err != nil {
			respond(nil, nil, fmt.Errorf("bad request: %w", err))
			continue
		}

		run := current()
		switch req.Method {
		case "tools.preferences", "mcp.manage", "spend.manage":
			if d.Manage == nil || run != nil {
				respond(req.ID, nil, fmt.Errorf("management requires an idle agent"))
				continue
			}
			result, err := d.Manage(ctx, req.Method, req.Params)
			respond(req.ID, result, err)
		case "memory.manage":
			var p struct {
				Action, ID, Text string
				Revision         int64
				Confirm          bool
			}
			if err := json.Unmarshal(req.Params, &p); err != nil {
				respond(req.ID, nil, err)
				continue
			}
			if p.Action != "" && (run != nil || !p.Confirm || d.Run.Plan) {
				respond(req.ID, nil, fmt.Errorf("confirm memory changes while idle in Act mode"))
				continue
			}
			result, err := editor.Apply(ctx, p.Action, p.ID, p.Text, p.Revision)
			respond(req.ID, result, err)
		case "process.list", "process.inspect", "process.stop", "permission.list", "permission.check", "agent.status", "tools.list", "memory.list":
			result, err := d.operator(ctx, req)
			respond(req.ID, result, err)
		case "session.rename", "session.pin", "session.delete", "session.compact":
			if run != nil {
				respond(req.ID, nil, fmt.Errorf("finish the active run before managing sessions"))
				continue
			}
			result, err := d.manageSession(req, d.Run.Env.WS.Root())
			respond(req.ID, result, err)
		case "workflow.schema", "workflow.validate", "session.list", "session.open", "session.image":
			result, err := d.inspect(ctx, req)
			respond(req.ID, result, err)
		case "input.submit", "input.list", "input.edit", "input.remove", "input.steering":
			result, err := run.input(req, d.Steering)
			respond(req.ID, result, err)
		case "run", "session.resume", "session.fork",
			"workflow.run", "workflow.review", "workflow.runs", "workflow.inspect", "workflow.test_step", "workflow.test":
			if run != nil {
				respond(req.ID, nil, fmt.Errorf("run already in progress"))
				continue
			}

			run, err := d.prepare(req, hub, emitter)
			if err != nil {
				respond(req.ID, nil, err)
				continue
			}
			runCtx, cancelFn := context.WithCancel(ctx)
			run.cancel = cancelFn
			runMu.Lock()
			active = run
			runMu.Unlock()
			if run.session != nil {
				emitter.Emit("run_start", map[string]any{"task": run.task, "session_id": run.sessionID, "run_id": run.id})
			} else {
				emitter.Emit("workflow_start", map[string]any{"method": req.Method, "run_id": run.id})
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer cancelFn()
				result, err := run.execute(runCtx)
				runMu.Lock()
				active = nil
				respond(req.ID, result, err)
				runMu.Unlock()
			}()
		case "respond":
			var params respondParams
			if err := json.Unmarshal(req.Params, &params); err != nil {
				respond(req.ID, nil, fmt.Errorf("bad respond params: %w", err))
				continue
			}

			if params.RunID != "" && (run == nil || run.id != params.RunID) {
				respond(req.ID, nil, fmt.Errorf("run is no longer active"))
				continue
			}
			if err := hub.Respond(params.Answer); err != nil {
				respond(req.ID, nil, err)
				continue
			}

			respond(req.ID, map[string]any{"ok": true}, nil)
		case "cancel":
			var params struct {
				RunID string `json:"run_id"`
			}
			if len(req.Params) > 0 {
				if err := json.Unmarshal(req.Params, &params); err != nil {
					respond(req.ID, nil, err)
					continue
				}
			}
			if run == nil || (params.RunID != "" && run.id != params.RunID) {
				respond(req.ID, nil, fmt.Errorf("no run in progress"))
				continue
			}
			run.cancel()
			respond(req.ID, map[string]any{"ok": true}, nil)
		default:
			respond(req.ID, nil, fmt.Errorf("unknown method %q", req.Method))
		}
	}
	// Stdin closed: no more requests will arrive, but an in-flight run
	// still owns its answer — drain it instead of abandoning it. This is
	// what makes piped one-shots (`printf ... | gektor -serve`) work
	// instead of racing startup against EOF. Exception: a run suspended
	// on a gate can never proceed — its answer was going to arrive on
	// the stdin that just closed — so cancel it instead of hanging.
	// Ctrl+C aborts everything immediately via the signal handler.
	wasPending := hub.HasPending()
	hub.Close()
	if wasPending || ctx.Err() != nil {
		if run := current(); run != nil {
			run.cancel()
		}
	}

	wg.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}

	if inputClosed {
		return sc.Err()
	}

	return nil
}

type lockedWriter struct {
	mu *sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	return l.w.Write(p)
}

type activeRun struct {
	id, sessionID, task string
	session             *runner.Session
	execute             func(context.Context) (any, error)
	cancel              context.CancelFunc
}

func (d Config) prepare(req request, hub *runner.GateHub, emitter *events.Emitter) (*activeRun, error) {
	method := req.Method
	if strings.HasPrefix(method, "workflow.") {
		if d.Workflow == nil {
			return nil, fmt.Errorf("workflow service unavailable")
		}
		if d.Run.Plan && method != "workflow.runs" && method != "workflow.inspect" {
			return nil, fmt.Errorf("plan mode only permits workflow inspection")
		}
		run := &activeRun{id: rand.Text()}
		run.execute = func(ctx context.Context) (any, error) {
			if d.Run.Env.RunTimeout > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, d.Run.Env.RunTimeout)
				defer cancel()
			}
			var gate permission.Gate
			if d.Permission != nil {
				gate = d.Permission(hub.Suspender())
			}
			return d.Workflow(ctx, method, req.Params, gate, func(name string, fields map[string]any) {
				fields["run_id"] = run.id
				emitter.Emit(name, fields)
			})
		}
		return run, nil
	}
	var p runParams
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return nil, fmt.Errorf("bad run params: %w", err)
	}

	cfg := d.Run
	cfg.Env.HistoryRoot = d.Sessions
	cfg.Task = p.Task
	var saved conversation.Snapshot
	if method == "run" {
		if strings.TrimSpace(p.Task) == "" || p.SessionID != "" {
			return nil, fmt.Errorf("run needs a task and no session_id")
		}
	} else {
		var err error
		saved, err = d.snapshot(p.SessionID, d.Run.Env.WS.Root())
		if err != nil {
			return nil, err
		}
		if saved.LaunchProfile != "" && saved.LaunchProfile != cfg.Env.LaunchProfile {
			return nil, fmt.Errorf("open this session with its saved launch profile before continuing")
		}
	}
	cfg.Images = nil
	for _, path := range p.Images {
		if strings.HasPrefix(path, "data:image/png;base64,") {
			if !cfg.Env.Vision || d.Sessions == "" {
				return nil, fmt.Errorf("images require vision")
			}
			full, err := saveImage(path, filepath.Join(filepath.Dir(d.Sessions), "images"))
			if err != nil {
				return nil, err
			}
			cfg.Images = append(cfg.Images, full)
			continue
		}
		full, err := cfg.Env.WS.Resolve(path)
		if err != nil {
			return nil, fmt.Errorf("image: %w", err)
		}
		cfg.Images = append(cfg.Images, full)
	}
	if method != "session.resume" {
		if err := os.MkdirAll(d.Sessions, 0700); err != nil {
			return nil, err
		}
		var id [4]byte
		rand.Read(id[:])
		dir := filepath.Join(d.Sessions, fmt.Sprintf("%x", id))
		err := os.Mkdir(dir, 0700)
		if err != nil {
			return nil, err
		}
		p.SessionID = filepath.Base(dir)
		title := conversation.TitleLine(p.Task)
		if title == "" {
			title = conversation.TitleFor(saved.History)
		}
		_ = conversation.WriteSessionTitle(dir, title)
	}
	cfg.StateFile = filepath.Join(d.sessionDir(p.SessionID), conversation.SnapshotFile)
	cfg.Answer = hub.Suspender()
	cfg.Events = emitter
	if d.Permission != nil {
		cfg.Env.Gate = d.Permission(cfg.Answer)
	}
	session, err := runner.New(cfg)
	if err != nil {
		return nil, err
	}
	run := &activeRun{id: rand.Text(), sessionID: p.SessionID, task: p.Task, session: session}
	run.execute = func(ctx context.Context) (any, error) {
		var answer string
		var err error
		switch method {
		case "session.resume":
			answer, err = session.Resume(ctx, saved.History, p.Task, cfg.Images...)
		case "session.fork":
			answer, err = session.Continue(ctx, saved.History, p.Task, cfg.Images...)
		default:
			answer, err = session.Run(ctx)
		}
		return map[string]any{"answer": answer, "session_id": run.sessionID, "run_id": run.id}, err
	}
	return run, nil
}
