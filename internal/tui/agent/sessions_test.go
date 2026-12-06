package agent

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/agentrun"
	"github.com/keshon/gektor/internal/conversation"
	"github.com/keshon/gektor/internal/llm"
	"github.com/keshon/gektor/internal/workspace"
)

// writeSessionState stores a history as state.json in root/<id>/,
// mirroring the on-disk session layout.
func writeSessionState(t testing.TB, root, id string, history []llm.Message) string {
	t.Helper()
	dir := filepath.Join(root, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(conversation.New(history))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "state.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func userHistory(tasks ...string) []llm.Message {
	var out []llm.Message
	for _, task := range tasks {
		out = append(out, llm.Message{Role: llm.RoleUser, Content: task})
		out = append(out, llm.Message{Role: llm.RoleAssistant, Content: "done"})
	}
	return out
}

// sessionsRootFor creates a library path; callers inject it into their model.
func sessionsRootFor(t *testing.T, base string) string {
	t.Helper()
	root := filepath.Join(base, "sessions")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	return root
}

// chdirSessions creates the relative fixture tree used by the browser tests.
func chdirSessions(t *testing.T, tmp string) string {
	t.Helper()
	t.Chdir(tmp)
	root := filepath.Join(".gektor", "tasks")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	return root
}

// listSessionsIn was deleted from production (nothing called it; scanSessions
// is the real path via refreshSessions). Tests still need a list call, so the
// wrapper lives here.
func listSessionsIn(root string) []sessionEntry {
	entries, _, _ := scanSessions(root, nil, true)
	return entries
}

func TestListSessions_TitlesAndOrder(t *testing.T) {
	tmp := t.TempDir()
	chdirSessions(t, tmp)
	tasks := filepath.Join(".gektor", "tasks")
	writeSessionState(t, tasks, "aaa", userHistory("fix the login bug"))
	oldDir := writeSessionState(t, tasks, "bbb", userHistory("add dark mode"))
	// bbb is older: newest-first must put aaa on top regardless of id.
	ago := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(filepath.Join(oldDir, "state.json"), ago, ago); err != nil {
		t.Fatal(err)
	}

	entries := listSessionsIn(filepath.Join(".gektor", "tasks"))
	if len(entries) != 2 {
		t.Fatalf("entries = %d, want 2", len(entries))
	}
	if entries[0].id != "aaa" || entries[0].title != "fix the login bug" {
		t.Fatalf("first = %+v, want aaa/fix the login bug", entries[0])
	}
	if entries[1].id != "bbb" || entries[1].title != "add dark mode" {
		t.Fatalf("second = %+v, want bbb/add dark mode", entries[1])
	}
	if entries[0].msgs != 2 {
		t.Fatalf("msgs = %d, want 2", entries[0].msgs)
	}
}

// Stored titles win over derived text; corrupt snapshots still appear
// (a broken session is one the user may want to delete).
func TestListSessions_TitleFileOverridesCorruptSurvives(t *testing.T) {
	tmp := t.TempDir()
	chdirSessions(t, tmp)
	tasks := filepath.Join(".gektor", "tasks")
	dir := writeSessionState(t, tasks, "aaa", userHistory("original task text"))
	if err := os.WriteFile(filepath.Join(dir, "title"), []byte("my label\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	badDir := filepath.Join(tasks, "bbb")
	if err := os.MkdirAll(badDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(badDir, "state.json"), []byte("{corrupt"), 0o644); err != nil {
		t.Fatal(err)
	}

	entries := listSessionsIn(filepath.Join(".gektor", "tasks"))
	if len(entries) != 2 {
		t.Fatalf("entries = %d, want 2", len(entries))
	}
	byID := map[string]sessionEntry{}
	for _, e := range entries {
		byID[e.id] = e
	}
	if byID["aaa"].title != "my label" {
		t.Fatalf("aaa title = %q, want stored title", byID["aaa"].title)
	}
	if byID["bbb"].title != "bbb" {
		t.Fatalf("bbb title = %q, want id fallback", byID["bbb"].title)
	}
}

func sessionsTestModel(t *testing.T, entries []sessionEntry) *Model {
	t.Helper()
	m := sizeModel(t, testModel())
	m.state = stDone
	m.sessionsRoot = filepath.Join(".gektor", "tasks")
	if len(entries) > 0 {
		m.sessionsRoot = filepath.Dir(entries[0].dir)
	}
	m.savedSessions = append([]sessionEntry(nil), entries...)
	m.sessions = &sessionsState{filter: newSearchInput(80), entries: entries, root: m.sessionRoot()}
	// Resume needs a session object for follow-ups; run.New validates
	// a full Env, so tests stub the constructor (production always
	// wires the real one in Run).
	m.newSession = func(task, stateFile string, images []string) (*agentrun.Session, error) {
		return &agentrun.Session{}, nil
	}
	return m
}

func TestSessions_RenameWritesTitleFile(t *testing.T) {
	tmp := t.TempDir()
	chdirSessions(t, tmp)
	dir := writeSessionState(t, filepath.Join(".gektor", "tasks"), "aaa", userHistory("original text"))
	m := sessionsTestModel(t, listSessionsIn(filepath.Join(".gektor", "tasks")))

	updated, _ := m.testUpdate(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
	mm := updated.(*Model)
	if mm.sessions.mode != sessRename {
		t.Fatalf("mode = %v, want sessRename", mm.sessions.mode)
	}
	mm.sessions.rename.SetValue("my session")
	updated, _ = mm.testUpdate(tea.KeyPressMsg{Code: tea.KeyEnter})
	mm = updated.(*Model)
	if mm.sessions.mode != sessList {
		t.Fatalf("mode = %v, want back to list", mm.sessions.mode)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "title"))
	if err != nil {
		t.Fatalf("title file missing: %v", err)
	}
	if string(raw) != "my session\n" {
		t.Fatalf("title file = %q", raw)
	}
	if mm.sessions.entries[0].title != "my session" {
		t.Fatalf("row title = %q, want refreshed rename", mm.sessions.entries[0].title)
	}
}

func TestSessions_EmptyRenameClearsTitle(t *testing.T) {
	tmp := t.TempDir()
	chdirSessions(t, tmp)
	tasks := filepath.Join(".gektor", "tasks")
	dir := writeSessionState(t, tasks, "aaa", userHistory("original text"))
	if err := os.WriteFile(filepath.Join(dir, "title"), []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := sessionsTestModel(t, listSessionsIn(filepath.Join(".gektor", "tasks")))

	updated, _ := m.testUpdate(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
	mm := updated.(*Model)
	mm.sessions.rename.SetValue("  ")
	updated, _ = mm.testUpdate(tea.KeyPressMsg{Code: tea.KeyEnter})
	mm = updated.(*Model)
	if _, err := os.Lstat(filepath.Join(dir, "title")); !os.IsNotExist(err) {
		t.Fatalf("title file still present after clearing")
	}
	if mm.sessions.entries[0].title != "original text" {
		t.Fatalf("row title = %q, want derived title back", mm.sessions.entries[0].title)
	}
}

func confirmSessionDelete(t *testing.T, m *Model) {
	t.Helper()
	snapshot, ok := m.chrome.FormSnapshot(m.chrome.DialogID())
	if !ok || !snapshot.Destructive || snapshot.Index != len(snapshot.Fields)+1 {
		t.Fatal("delete confirmation must open with Cancel focused")
	}
	m.testUpdate(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	m.testUpdate(tea.KeyPressMsg{Code: tea.KeyEnter})
}

func TestSessions_DeleteRemovesDir(t *testing.T) {
	tmp := t.TempDir()
	chdirSessions(t, tmp)
	tasks := filepath.Join(".gektor", "tasks")
	writeSessionState(t, tasks, "aaa", userHistory("one"))
	writeSessionState(t, tasks, "bbb", userHistory("two"))
	m := sessionsTestModel(t, listSessionsIn(filepath.Join(".gektor", "tasks")))
	// Select the second row, whichever session sorted there.
	updated, _ := m.testUpdate(tea.KeyPressMsg{Code: tea.KeyDown})
	mm := updated.(*Model)
	victim := mm.sessions.entries[mm.sessions.Cursor]
	updated, _ = mm.testUpdate(tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl})
	mm = updated.(*Model)
	confirmSessionDelete(t, mm)
	if _, err := os.Lstat(victim.dir); !os.IsNotExist(err) {
		t.Fatalf("session dir still present after delete")
	}
	if len(mm.sessions.entries) != 1 {
		t.Fatalf("entries = %+v, want one survivor", mm.sessions.entries)
	}
	if mm.sessions.entries[0].dir == victim.dir {
		t.Fatalf("deleted session still listed")
	}
}

func TestSessions_DeleteActiveUnloadsFirst(t *testing.T) {
	tmp := t.TempDir()
	chdirSessions(t, tmp)
	dir := writeSessionState(t, filepath.Join(".gektor", "tasks"), "aaa", userHistory("live"))
	m := sessionsTestModel(t, listSessionsIn(filepath.Join(".gektor", "tasks")))
	m.stateFile = filepath.Join(dir, "state.json")
	m.sess = &agentrun.Session{}
	m.transcript.blocks = []block{answerBlock("old transcript")}

	updated, _ := m.testUpdate(tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl})
	mm := updated.(*Model)
	confirmSessionDelete(t, mm)
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Fatalf("session dir still present after delete")
	}
	if mm.sess != nil || mm.stateFile != "" {
		t.Fatal("active session not unloaded before delete")
	}
	if len(mm.sessions.entries) != 0 {
		t.Fatalf("entries = %+v, want empty", mm.sessions.entries)
	}
}

func TestSessions_DeleteActiveRefusesWhileRunning(t *testing.T) {
	tmp := t.TempDir()
	chdirSessions(t, tmp)
	dir := writeSessionState(t, filepath.Join(".gektor", "tasks"), "aaa", userHistory("live"))
	m := sessionsTestModel(t, listSessionsIn(filepath.Join(".gektor", "tasks")))
	m.state = stRunning
	m.stateFile = filepath.Join(dir, "state.json")

	updated, _ := m.testUpdate(tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl})
	mm := updated.(*Model)
	confirmSessionDelete(t, mm)
	if _, err := os.Lstat(dir); err != nil {
		t.Fatalf("session deleted mid-run: %v", err)
	}
	if mm.sessions.flash == "" {
		t.Fatal("no refusal message shown")
	}
}

// Enter switches sessions: stateFile swaps, the transcript rebuilds
// from history, follow-ups continue via Resume. Harness notices remain
// visible; the system prompt stays out of the Identity.
func TestSessions_EnterResumesWithHistory(t *testing.T) {
	tmp := t.TempDir()
	chdirSessions(t, tmp)
	history := []llm.Message{
		{Role: llm.RoleSystem, Content: "system prompt"},
		{Role: llm.RoleUser, Content: "[harness] verify yourself"},
		{Role: llm.RoleUser, Content: "build the widget"},
		{Role: llm.RoleAssistant, Content: "on it", ToolCalls: []llm.ToolCall{
			{ID: "c1", Name: "list_files", Arguments: json.RawMessage(`{"path":"."}`)},
		}},
		{Role: llm.RoleTool, ToolCallID: "c1", Content: "a.go\nb.go\n"},
		{Role: llm.RoleAssistant, Content: "widget built"},
	}
	dir := writeSessionState(t, filepath.Join(".gektor", "tasks"), "aaa", history)
	m := sessionsTestModel(t, listSessionsIn(filepath.Join(".gektor", "tasks")))
	m.wsRoot = t.TempDir()
	assignSavedWorkspace(t, filepath.Join(m.sessions.entries[0].dir, "state.json"), m.wsRoot)

	updated, _ := m.testUpdate(tea.KeyPressMsg{Code: tea.KeyEnter})
	mm := updated.(*Model)
	if mm.sessions != nil {
		t.Fatal("screen did not close after resume")
	}
	if mm.stateFile != filepath.Join(dir, "state.json") {
		t.Fatalf("stateFile = %q, want the resumed snapshot", mm.stateFile)
	}
	if mm.sess == nil {
		t.Fatal("no session built for follow-ups")
	}
	var texts []string
	for _, b := range mm.transcript.blocks {
		texts = append(texts, b.text, b.result)
	}
	joined := strings.Join(texts, "\n")
	for _, want := range []string{"opened", "[harness] verify yourself", "build the widget", "on it", "list_files", "a.go", "widget built"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("transcript missing %q:\n%s", want, joined)
		}
	}
	for _, banned := range []string{"system prompt"} {
		if strings.Contains(joined, banned) {
			t.Fatalf("transcript leaked %q", banned)
		}
	}
}

// Opening a session reads its snapshot. A corrupt snapshot now leaves an
// empty transcript instead of silently showing whatever the recovery log
// last held, which is the honest outcome when there is no second copy.
func TestSessions_OpenCorruptSnapshot(t *testing.T) {
	tmp := t.TempDir()
	chdirSessions(t, tmp)
	dir := writeSessionState(t, filepath.Join(".gektor", "tasks"), "broken", userHistory("was fine"))
	path := filepath.Join(dir, "state.json")
	if err := os.WriteFile(path, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}

	entries := listSessionsIn(filepath.Join(".gektor", "tasks"))
	if len(entries) != 1 || entries[0].status != "Unreadable" {
		t.Fatalf("a corrupt snapshot must be listed as such: %+v", entries)
	}
}

// Resume needs rest: switching mid-run would orphan the in-flight turn.
func TestSessions_EnterRefusesWhileRunning(t *testing.T) {
	tmp := t.TempDir()
	chdirSessions(t, tmp)
	writeSessionState(t, filepath.Join(".gektor", "tasks"), "aaa", userHistory("task"))
	m := sessionsTestModel(t, listSessionsIn(filepath.Join(".gektor", "tasks")))
	m.state = stRunning

	updated, _ := m.testUpdate(tea.KeyPressMsg{Code: tea.KeyEnter})
	mm := updated.(*Model)
	if mm.sessions == nil {
		t.Fatal("screen closed despite refused resume")
	}
	if mm.sessions.flash == "" {
		t.Fatal("no refusal message shown")
	}
}

// The list scrolls under a stationary viewport: rows past capacity
// are unreachable without it, which is how a long list shipped
// unclipped-but-unbrowsable.
func TestSessions_ListScrollsToCursor(t *testing.T) {
	tmp := t.TempDir()
	chdirSessions(t, tmp)
	tasks := filepath.Join(".gektor", "tasks")
	for i := 0; i < 20; i++ {
		id := "s" + twoDigits(i)
		writeSessionState(t, tasks, id, userHistory("task "+id))
	}
	m := sessionsTestModel(t, listSessionsIn(filepath.Join(".gektor", "tasks")))
	visible := m.sessVisible()
	if visible >= 20 {
		t.Fatalf("visible = %d, test needs overflow", visible)
	}
	for i := 0; i < 15; i++ {
		updated, _ := m.testUpdate(tea.KeyPressMsg{Code: tea.KeyDown})
		m = updated.(*Model)
	}
	if m.sessions.Cursor != 15 {
		t.Fatalf("cursor = %d, want 14", m.sessions.Cursor)
	}
	if m.sessions.Offset != 15-visible+1 {
		t.Fatalf("offset = %d, want %d", m.sessions.Offset, 15-visible+1)
	}
	// Order-agnostic: the window holds exactly the visible slice
	// around the cursor, whatever mtime order put there.
	selected := m.sessions.entries[15].title
	hidden := m.sessions.entries[0].title
	view := m.testView().Content
	if strings.Contains(view, hidden) {
		t.Fatalf("top entry %q still rendered past the scroll window", hidden)
	}
	if !strings.Contains(view, selected) {
		t.Fatalf("selected entry %q not rendered", selected)
	}
	if !strings.Contains(view, "16/20") {
		t.Fatal("position missing from hint line")
	}
}

func TestSessions_PageKeysMoveByViewport(t *testing.T) {
	tmp := t.TempDir()
	chdirSessions(t, tmp)
	tasks := filepath.Join(".gektor", "tasks")
	for i := 0; i < 20; i++ {
		id := "s" + twoDigits(i)
		writeSessionState(t, tasks, id, userHistory("task "+id))
	}
	m := sessionsTestModel(t, listSessionsIn(filepath.Join(".gektor", "tasks")))
	visible := m.sessVisible()

	updated, _ := m.testUpdate(tea.KeyPressMsg{Code: tea.KeyPgDown})
	m = updated.(*Model)
	if m.sessions.Cursor != visible {
		t.Fatalf("cursor = %d, want one page (%d)", m.sessions.Cursor, visible)
	}
	updated, _ = m.testUpdate(tea.KeyPressMsg{Code: tea.KeyPgUp})
	m = updated.(*Model)
	if m.sessions.Cursor != 0 || m.sessions.Offset != 0 {
		t.Fatalf("cursor/offset = %d/%d, want 0/0", m.sessions.Cursor, m.sessions.Offset)
	}
}

func twoDigits(i int) string {
	if i < 10 {
		return "0" + string(rune('0'+i))
	}
	return "1" + string(rune('0'+i-10))
}

func TestSessions_CommandOpensAndEscCloses(t *testing.T) {
	m := sizeModel(t, testModel())
	m.state = stDone
	updated, _ := m.command("/sessions")
	mm := updated.(*Model)
	if mm.sessions == nil {
		t.Fatal("/sessions did not open the screen")
	}
	// The overlay owns the bottom bar (slim line, no input): the list
	// gains the freed rows, and closing hands them back.
	if mm.transcript.Viewport.Height() != 24-7-mm.footerRows() {
		t.Fatalf("sessions viewport height = %d, want 15", mm.transcript.Viewport.Height())
	}
	updated, _ = mm.testUpdate(tea.KeyPressMsg{Code: tea.KeyEsc})
	mm = updated.(*Model)
	if mm.sessions != nil {
		t.Fatal("esc did not close the screen")
	}
	if mm.transcript.Viewport.Height() != 24-7-mm.footerRows() {
		t.Fatalf("closed viewport height = %d, want 15", mm.transcript.Viewport.Height())
	}
}

// A terminal resize refits the viewport: stale heights clip content
// by the delta, which reads as a one-line scroll shortfall.
func TestViewportRefitsOnResize(t *testing.T) {
	m := sizeModel(t, testModel())
	m.state = stDone
	updated, _ := m.testUpdate(tea.WindowSizeMsg{Width: 80, Height: 30})
	mm := updated.(*Model)
	if mm.transcript.Viewport.Height() != 30-7-mm.footerRows() {
		t.Fatalf("resized viewport height = %d, want 21", mm.transcript.Viewport.Height())
	}
}

func TestSessions_ResumeShowsLatestReply(t *testing.T) {
	tmp := t.TempDir()
	chdirSessions(t, tmp)
	history := compactTestHistory(15)
	history = append(history, llm.Message{Role: llm.RoleAssistant, Content: "Latest saved reply"})
	writeSessionState(t, filepath.Join(".gektor", "tasks"), "aaa", history)
	m := sessionsTestModel(t, listSessionsIn(filepath.Join(".gektor", "tasks")))
	m.wsRoot = t.TempDir()
	assignSavedWorkspace(t, filepath.Join(m.sessions.entries[0].dir, "state.json"), m.wsRoot)
	m.hideSYS, m.hideTools, m.hideNames, m.hideLabels = true, true, true, true
	m.setMinimal(true)
	m.transcript.compact = false
	appearance := m.currentAppearance()
	updated, _ := m.testUpdate(tea.KeyPressMsg{Code: tea.KeyEnter})
	mm := updated.(*Model)
	if mm.sessions != nil {
		t.Fatal("screen did not close after resume")
	}
	if !mm.transcript.Follow || !mm.transcript.Viewport.AtBottom() || !strings.Contains(mm.transcript.Viewport.View(), "Latest saved reply") {
		t.Fatal("resume must land at the latest reply with follow on")
	}
	if mm.currentAppearance() != appearance {
		t.Fatal("opening history reset View preferences")
	}
}

func TestSessions_HelpListsCommand(t *testing.T) {
	found := false
	for _, s := range helpSections() {
		for _, r := range s.rows {
			if r[0] == "/sessions" {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("help has no /sessions row — command will rot undocumented")
	}
}

func compactTestHistory(n int) []llm.Message {
	history := []llm.Message{
		{Role: llm.RoleSystem, Content: "sys"},
		{Role: llm.RoleUser, Content: "big task"},
	}
	for i := 0; i < n; i++ {
		history = append(history,
			llm.Message{Role: llm.RoleAssistant, Content: "step done"},
			llm.Message{Role: llm.RoleUser, Content: "keep going"},
		)
	}
	return history
}

// /compact shrinks the snapshot in place and rebuilds the transcript
// from it: display and context agree on what was dropped.
func TestCommand_CompactShrinksAndRerenders(t *testing.T) {
	tmp := t.TempDir()
	chdirSessions(t, tmp)
	dir := writeSessionState(t, filepath.Join(".gektor", "tasks"), "aaa", compactTestHistory(15))
	m := sizeModel(t, testModel())
	m.state = stDone
	m.stateFile = filepath.Join(dir, "state.json")
	m.input.SetValue("/compact")

	updated, _ := m.testUpdate(tea.KeyPressMsg{Code: tea.KeyTab})
	updated, _ = updated.(*Model).Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	mm := updated.(*Model)
	if len(mm.transcript.blocks) < 2 || !strings.Contains(mm.transcript.blocks[len(mm.transcript.blocks)-2].text, "compacted:") || !strings.Contains(mm.transcript.blocks[len(mm.transcript.blocks)-1].contextText, "Earlier history was compacted") {
		t.Fatalf("blocks = %+v, want a local compaction marker followed by model context", mm.transcript.blocks)
	}
	loaded, err := agent.LoadState(mm.stateFile)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded) >= 32 {
		t.Fatalf("snapshot still holds %d messages", len(loaded))
	}
	// Follow-ups continue on the compacted history, not the old one.
	if mm.stateFile != filepath.Join(dir, "state.json") {
		t.Fatal("compact must not switch sessions")
	}
}

func TestCommand_CompactNeedsSession(t *testing.T) {
	m := sizeModel(t, testModel())
	m.state = stDone
	m.input.SetValue("/compact")
	updated, _ := m.testUpdate(tea.KeyPressMsg{Code: tea.KeyTab})
	updated, _ = updated.(*Model).Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	mm := updated.(*Model)
	if len(mm.transcript.blocks) == 0 || !strings.Contains(mm.transcript.blocks[0].text, "no active session") {
		t.Fatalf("blocks = %+v, want the no-session error", mm.transcript.blocks)
	}
}

func TestCommand_CompactNothingToDrop(t *testing.T) {
	tmp := t.TempDir()
	chdirSessions(t, tmp)
	dir := writeSessionState(t, filepath.Join(".gektor", "tasks"), "aaa", userHistory("small"))
	m := sizeModel(t, testModel())
	m.state = stDone
	m.stateFile = filepath.Join(dir, "state.json")
	m.input.SetValue("/compact")
	updated, _ := m.testUpdate(tea.KeyPressMsg{Code: tea.KeyTab})
	updated, _ = updated.(*Model).Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	mm := updated.(*Model)
	if len(mm.transcript.blocks) != 1 || !strings.Contains(mm.transcript.blocks[0].text, "nothing to compact") {
		t.Fatalf("blocks = %+v, want the no-op marker", mm.transcript.blocks)
	}
}

// Compacting jumps to the bottom even when scrolled up: the marker and
// shrunken tail must be on screen, or the command looks like a no-op.
func TestCommand_CompactForcesBottom(t *testing.T) {
	tmp := t.TempDir()
	chdirSessions(t, tmp)
	dir := writeSessionState(t, filepath.Join(".gektor", "tasks"), "aaa", compactTestHistory(15))
	m := sizeModel(t, testModel())
	m.state = stDone
	m.stateFile = filepath.Join(dir, "state.json")
	m.transcript.Viewport.GotoTop()
	m.transcript.Follow = false
	m.input.SetValue("/compact")
	updated, _ := m.testUpdate(tea.KeyPressMsg{Code: tea.KeyTab})
	updated, _ = updated.(*Model).Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	mm := updated.(*Model)
	if !mm.transcript.Follow || !mm.transcript.Viewport.AtBottom() {
		t.Fatal("compact must re-arm follow and jump to bottom")
	}
}

// @paths attach existing images and strip from the text; anything
// else stays literal (emails must survive), except a present
// non-image file, which is certainly a mistake.
func TestSplitAttachments(t *testing.T) {
	dir := t.TempDir()
	ws, err := workspace.New(dir)
	if ws != nil {
		t.Cleanup(func() { ws.Close() })
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "shot.png"), []byte("\x89PNG\r\n\x1a\nfake"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	clean, images, err := splitAttachments(ws, "look @shot.png please")
	if err != nil {
		t.Fatal(err)
	}
	if clean != "look  please" || len(images) != 1 || !llm.IsImagePath(images[0]) {
		t.Fatalf("clean=%q images=%v", clean, images)
	}

	clean, images, err = splitAttachments(ws, "mail me@home and @missing.png")
	if err == nil || !strings.Contains(err.Error(), "was not attached") {
		t.Fatalf("missing image must not silently become text: %q %v %v", clean, images, err)
	}

	// Quoted spans survive spaces: Windows screenshot names.
	if err := os.WriteFile(filepath.Join(dir, "my shot.png"), []byte("\x89PNG\r\n\x1a\nfake"), 0o644); err != nil {
		t.Fatal(err)
	}
	clean, images, err = splitAttachments(ws, `describe @"my shot.png" now`)
	if err != nil {
		t.Fatal(err)
	}
	if clean != "describe  now" || len(images) != 1 || filepath.Base(images[0]) != "my shot.png" {
		t.Fatalf("quoted: clean=%q images=%v", clean, images)
	}
	if _, _, err = splitAttachments(ws, `look @"nope.png"`); err == nil {
		t.Fatal("quoted missing file must error, not ride as text")
	}

	if clean, _, err = splitAttachments(ws, "read @notes.txt"); err != nil || !strings.Contains(clean, "Workspace file \"notes.txt\"") {
		t.Fatalf("text reference missing: %q %v", clean, err)
	}
	if _, _, err = splitAttachments(nil, "look @shot.png"); err != nil {
		t.Fatal(err)
	}
}

// A fresh follow-up with @path reaches the session constructor.

// Drive only the queued disk commands; the normal event reader remains parked.
func finishSessionRefresh(t *testing.T, m *Model) {
	t.Helper()
	var execute func(tea.Cmd)
	execute = func(cmd tea.Cmd) {
		if cmd == nil {
			return
		}
		msg := cmd()
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, item := range batch {
				execute(item)
			}
			return
		}
		if _, ok := msg.(sessionsLoadedMsg); !ok {
			t.Fatalf("unexpected queued message %T", msg)
		}
		m.testUpdate(msg)
	}
	execute(m.takeCommands())
}

func TestSplitAttachmentsThroughWorkspaceAlias(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "notes.txt"), []byte("aliased file"), 0600); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "workspace")
	if err := os.Symlink(root, alias); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("directory symlinks unavailable: %v", err)
		}
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Remove(alias); err != nil {
			t.Error(err)
		}
	})
	ws, err := workspace.New(alias)
	if ws != nil {
		t.Cleanup(func() { ws.Close() })
	}
	if err != nil {
		t.Fatal(err)
	}
	text, _, err := splitAttachments(ws, "read @notes.txt")
	if err != nil || !strings.Contains(text, "Workspace file \"notes.txt\"") || !strings.Contains(text, "aliased file") {
		t.Fatalf("invalid reference through alias: %q %v", text, err)
	}
}

func TestOpeningSessionRevokesApprovalsOnlyAfterSuccess(t *testing.T) {
	m := sessionsTestModel(t, nil)
	m.approvals.Remember("write_file", "notes.txt")
	m.approvals.SetFullAccess(true)
	m.newSession = func(task, stateFile string, images []string) (*agentrun.Session, error) {
		return nil, errors.New("cannot open")
	}
	entry := sessionEntry{dir: t.TempDir(), title: "Other"}
	snapshot := conversation.Snapshot{History: userHistory("other")}
	_, err := m.activateSavedSession(entry, snapshot)
	if err == nil {
		t.Fatal("expected construction error")
	}
	if !m.approvals.FullAccess() || m.approvals.Count() != 1 {
		t.Fatal("failed open changed current access")
	}

	m.newSession = func(task, stateFile string, images []string) (*agentrun.Session, error) {
		return &agentrun.Session{}, nil
	}
	_, err = m.activateSavedSession(entry, snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if m.approvals.FullAccess() || m.approvals.Count() != 0 {
		t.Fatal("opened session inherited access")
	}
}
