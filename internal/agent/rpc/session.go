package rpc

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/conversation"
)

func (d Config) inspect(ctx context.Context, req request) (any, error) {
	switch req.Method {
	case "workflow.schema":
		if d.WorkflowSchema == nil {
			return nil, fmt.Errorf("workflow schema unavailable")
		}
		if len(req.Params) == 0 {
			req.Params = json.RawMessage(`{}`)
		}
		return d.WorkflowSchema(ctx, req.Params)
	case "workflow.validate":
		if d.ValidateDraft == nil {
			return nil, fmt.Errorf("workflow validation unavailable")
		}
		var p struct {
			Recipe json.RawMessage `json:"recipe"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return nil, err
		}
		if len(p.Recipe) == 0 {
			return nil, fmt.Errorf("recipe required")
		}
		return d.ValidateDraft(p.Recipe)
	case "session.list":
		return d.list(ctx, d.Run.Env.WS.Root(), "")
	}
	var p struct {
		ID          string `json:"session_id"`
		Start       int    `json:"start"`
		Count       int    `json:"count"`
		Offset      int    `json:"offset"`
		Structured  bool   `json:"structured"`
		Attachments bool   `json:"attachments"`
		Attachment  string `json:"attachment"`
		Full        bool   `json:"full"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return nil, err
	}
	s, err := d.snapshot(p.ID, d.Run.Env.WS.Root())
	if err != nil {
		return nil, err
	}
	if p.Start == 0 {
		p.Start = 1
	}
	if req.Method == "session.image" {
		return s.SessionImage(ctx, d.Sessions, p.Attachment, p.Full)
	}
	var rows []conversation.HistoryRow
	if p.Structured {
		rows, err = conversation.PageTranscript(ctx, s, p.Start, p.Count, p.Offset, p.Attachments)
	} else {
		rows, err = conversation.PageHistory(s, p.Start, p.Count, p.Offset)
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{"session_id": p.ID, "rows": rows, "total": len(s.History), "context_start": s.ContextStart, "last_request": s.LastRequest}, nil
}

// TUI sessions and CLI tasks can have the same local ID.
func (d Config) sessionDir(id string) string {
	root := d.Directory
	if name, ok := strings.CutPrefix(id, "tui:"); ok {
		root, id = d.Sessions, name
	}
	if root == "" || !filepath.IsLocal(id) || filepath.Base(id) != id || id == "." || strings.ContainsAny(id, `\:`) {
		return ""
	}
	return filepath.Join(root, id)
}

// Only the launched workspace's own task IDs are valid. Never accept snapshot paths.
func (d Config) snapshot(id, workspace string) (conversation.Snapshot, error) {
	s, err := d.readSnapshot(id)
	if err != nil {
		return conversation.Snapshot{}, err
	}
	if s.Workspace != workspace {
		return conversation.Snapshot{}, fmt.Errorf("session unavailable in this workspace")
	}
	return s, nil
}

func (d Config) readSnapshot(id string) (conversation.Snapshot, error) {
	var empty conversation.Snapshot
	dir := d.sessionDir(id)
	if dir == "" {
		return empty, fmt.Errorf("invalid session_id")
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return empty, fmt.Errorf("unknown session")
	}
	path := filepath.Join(dir, conversation.SnapshotFile)
	info, err = os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return empty, fmt.Errorf("unknown session")
	}
	s, err := conversation.Load(path)
	if err != nil {
		return empty, err
	}
	if s.Workspace == "" || len(s.History) == 0 {
		return empty, fmt.Errorf("session unavailable in this workspace")
	}
	return s, nil
}

// ManageSession applies local library edits without changing an agent's workspace.
// The workspace is checked against the saved session and never used as a path.
func ManageSession(tasks, sessions, workspace, method string, params json.RawMessage) (any, error) {
	switch method {
	case "session.rename", "session.pin", "session.delete":
	default:
		return nil, fmt.Errorf("unknown library operation")
	}
	d := Config{Directory: tasks, Sessions: sessions}
	return d.manageSession(request{Method: method, Params: params}, workspace)
}

func (d Config) manageSession(req request, workspace string) (any, error) {
	var p struct {
		ID      string `json:"session_id"`
		Title   string `json:"title"`
		Pinned  *bool  `json:"pinned"`
		Confirm bool   `json:"confirm"`
	}
	err := json.Unmarshal(req.Params, &p)
	if err != nil {
		return nil, err
	}
	_, err = d.snapshot(p.ID, workspace)
	if err != nil {
		return nil, err
	}
	dir := d.sessionDir(p.ID)
	switch req.Method {
	case "session.rename":
		title := conversation.TitleLine(p.Title)
		if title == "" {
			return nil, fmt.Errorf("title required")
		}
		return struct{}{}, conversation.WriteSessionTitle(dir, title)
	case "session.pin":
		if p.Pinned == nil {
			return nil, fmt.Errorf("pinned required")
		}
		return struct{}{}, conversation.SetSessionPinned(dir, *p.Pinned)
	case "session.compact":
		if !p.Confirm {
			return nil, fmt.Errorf("confirm compaction first")
		}
		before, after, _, err := agent.CompactFile(filepath.Join(dir, conversation.SnapshotFile), agent.DefaultCompactKeepSteps)
		return map[string]int{"before": before, "after": after}, err
	case "session.delete":
		if !p.Confirm {
			return nil, fmt.Errorf("confirm deletion first")
		}
		return struct{}{}, conversation.RemoveSession(dir)
	default:
		return nil, fmt.Errorf("unknown session operation")
	}
}

type summary struct {
	Path          string    `json:"session_path,omitempty"`
	LaunchProfile string    `json:"launch_profile,omitempty"`
	Workspace     string    `json:"workspace"`
	Pinned        bool      `json:"pinned,omitempty"`
	ID            string    `json:"session_id"`
	Title         string    `json:"title"`
	Updated       time.Time `json:"updated"`
}

// SearchSessions returns matching IDs without exporting transcripts to the renderer.
func SearchSessions(ctx context.Context, tasks, sessions, query string) ([]string, error) {
	d := Config{Directory: tasks, Sessions: sessions}
	rows, err := d.list(ctx, "", strings.ToLower(query))
	if err != nil {
		return nil, err
	}
	hits := make([]string, 0, len(rows))
	for _, row := range rows {
		hits = append(hits, row.ID)
	}
	return hits, nil
}

// SessionIndex lists saved titles without opening a workspace or starting a backend.
// Only the local CLI may enumerate workspaces. RPC session.list stays scoped.
func SessionIndex(ctx context.Context, tasks, sessions string) (json.RawMessage, error) {
	d := Config{Directory: tasks, Sessions: sessions}
	rows, err := d.list(ctx, "", "")
	if err != nil {
		return nil, err
	}
	for i := range rows {
		rows[i].Path, err = filepath.Abs(d.sessionDir(rows[i].ID))
		if err != nil {
			return nil, err
		}
	}
	return json.Marshal(rows)
}

func (d Config) list(ctx context.Context, workspace, query string) ([]summary, error) {
	rows, err := d.summaries(ctx, d.Directory, "", workspace, query)
	if err != nil {
		return nil, err
	}
	if d.Sessions != "" {
		tui, err := d.summaries(ctx, d.Sessions, "tui:", workspace, query)
		if err != nil {
			return nil, err
		}
		rows = append(rows, tui...)
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Updated.After(rows[j].Updated) })
	return rows, nil
}

func (d Config) summaries(ctx context.Context, root, prefix, workspace, query string) ([]summary, error) {
	rows := []summary{}
	dirs, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return rows, nil
	}
	if err != nil {
		return nil, err
	}
	for _, entry := range dirs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !entry.IsDir() {
			continue
		}
		id := prefix + entry.Name()
		s, err := d.readSnapshot(id)
		if err != nil || (workspace != "" && s.Workspace != workspace) {
			continue
		}
		if query != "" {
			found := false
			for _, msg := range s.History {
				if strings.Contains(strings.ToLower(msg.Content), query) {
					found = true
					break
				}
			}
			if !found {
				continue
			}
		}
		dir := d.sessionDir(id)
		info, err := os.Stat(filepath.Join(dir, conversation.SnapshotFile))
		if err != nil {
			continue
		}
		title := conversation.ReadSessionTitle(dir)
		if title == "" {
			title = conversation.TitleFor(s.History)
		}
		rows = append(rows, summary{LaunchProfile: s.LaunchProfile, Workspace: s.Workspace, ID: id, Title: title, Updated: info.ModTime(), Pinned: conversation.SessionPinned(dir)})
	}

	return rows, nil
}

func (r *activeRun) input(req request, steering func(*bool) (bool, error)) (any, error) {
	var p struct {
		RunID   string `json:"run_id"`
		ID      uint64 `json:"id"`
		Text    string `json:"text"`
		Enabled *bool  `json:"enabled"`
		Persist bool   `json:"persist"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return nil, err
	}
	if req.Method == "input.steering" && p.Persist {
		if steering == nil {
			return nil, fmt.Errorf("steering preferences unavailable")
		}
		if p.RunID != "" && (r == nil || r.session == nil || p.RunID != r.id) {
			return nil, fmt.Errorf("run is no longer active")
		}
		if p.Enabled != nil && r != nil && p.RunID == "" {
			return nil, fmt.Errorf("active run ID required")
		}
		enabled, err := steering(p.Enabled)
		if err != nil {
			return nil, err
		}
		if p.RunID != "" && p.Enabled != nil {
			r.session.SetSteering(enabled)
		}
		return map[string]bool{"enabled": enabled}, nil
	}
	if r == nil || r.session == nil || p.RunID != r.id {
		return nil, fmt.Errorf("run is no longer active")
	}
	var err error
	switch req.Method {
	case "input.submit":
		err = r.session.Submit(p.Text)
	case "input.edit":
		err = r.session.EditInput(p.ID, p.Text)
	case "input.remove":
		err = r.session.RemoveInput(p.ID)
	case "input.steering":
		if p.Enabled == nil {
			return nil, fmt.Errorf("enabled required")
		}
		r.session.SetSteering(*p.Enabled)
	}
	if err != nil {
		return nil, err
	}
	pending := r.session.PendingInputs()
	rows := make([]map[string]any, 0, len(pending))
	for _, item := range pending {
		rows = append(rows, map[string]any{"id": item.ID, "text": item.Message.Content, "received": item.Received})
	}
	return map[string]any{"run_id": r.id, "items": rows}, nil
}
