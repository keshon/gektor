package agent

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/keshon/gektor/internal/conversation"
	toolhistory "github.com/keshon/gektor/internal/tools/history"
	"github.com/keshon/gektor/pkg/tui/components/form"
	"github.com/keshon/gektor/pkg/tui/components/table"
	"github.com/keshon/gektor/pkg/tui/screen"
)

type historySearchResult struct {
	dialog screen.DialogID
	search toolhistory.Search
	query  toolhistory.Query
	page   toolhistory.Results
	err    error
}

func (m *Model) openHistorySearch(query, scope string) {
	if m.state != stDone {
		m.appendBlock(markerBlock("Finish this turn before opening another session."))
		return
	}
	if scope == "" {
		scope = "workspace"
	}
	m.openForm(screen.Form{
		Title: "Search saved sessions", ApplyLabel: "Search",
		Fields:  []form.Field{{Key: "query", Label: "Text", Value: query}, {Key: "scope", Label: "Scope", Value: scope}},
		Choices: map[string][]string{"scope": {"workspace", "all"}},
	}, func(values map[string]string) error {
		query := strings.TrimSpace(values["query"])
		if query == "" {
			return fmt.Errorf("enter text to find")
		}
		m.findHistory(toolhistory.Query{Query: query, Scope: values["scope"]})
		return nil
	})
}

func (m *Model) findHistory(query toolhistory.Query) {
	m.chrome.Open("Search saved sessions", []string{"Searching…"})
	search := toolhistory.Search{Root: m.sessionRoot(), Workspace: m.wsRoot, CurrentPath: m.stateFile}
	dialog, base := m.chrome.DialogID(), m.base
	if base == nil {
		base = context.Background()
	}
	m.pendingCommands = append(m.pendingCommands, m.workerCommand(func() tea.Msg {
		ctx, cancel := context.WithTimeout(base, 5*time.Second)
		defer cancel()
		page, err := search.Find(ctx, query)
		return historySearchResult{dialog: dialog, search: search, query: query, page: page, err: err}
	}))
}

func (m *Model) showHistoryResults(result historySearchResult) {
	if result.dialog != m.chrome.DialogID() || result.search.Root != m.sessionRoot() || result.search.Workspace != m.wsRoot {
		return
	}
	if result.err != nil {
		m.chrome.Open("Search saved sessions", []string{result.err.Error()})
		return
	}
	rows := make([]table.Row, 0, len(result.page.Matches))
	for _, match := range result.page.Matches {
		excerpt := strings.Join(strings.Fields(match.Text), " ")
		rows = append(rows, table.Row{
			ID: historyMatchID(match), Cells: []string{excerpt},
			Detail: fmt.Sprintf("Session %s · message %d · %s", match.SessionID, match.ID, match.Role),
		})
	}
	description := fmt.Sprintf("Matches for %q", result.query.Query)
	if result.page.Skipped > 0 {
		description += fmt.Sprintf(" · %d unreadable or oversized archives skipped", result.page.Skipped)
	}
	m.chrome.PresentDialog(screen.Dialog{Title: "Session search results", PreferredWidth: 84, Table: &screen.Table{
		Rows: rows, Columns: []table.Column{{}}, Description: description, SelectedDetail: true,
		EmptyMessage: "No matches on this page.",
		Actions: []table.Action{
			{ID: "open", Label: "Open message", Key: "enter", Enabled: len(rows) > 0},
			{ID: "next", Label: "Next page", Key: "n", Enabled: result.page.NextSessionID != ""},
			{ID: "search", Label: "New search…", Key: "s", Enabled: true, Overflow: true},
		},
	}})
	result.dialog = m.chrome.DialogID()
	m.historyResults = result
}

func historyMatchID(match toolhistory.Match) string {
	return fmt.Sprintf("%s:%d", match.SessionID, match.ID)
}

func (m *Model) historyResultAction(action, id string) tea.Cmd {
	result := m.historyResults
	switch action {
	case "search":
		m.openHistorySearch(result.query.Query, result.query.Scope)
	case "next":
		if result.page.NextSessionID != "" {
			query := result.query
			query.SessionID, query.Start = result.page.NextSessionID, result.page.NextStart
			m.findHistory(query)
		}
	case "open":
		for _, match := range result.page.Matches {
			if historyMatchID(match) == id {
				return m.openHistoryMatch(result, match)
			}
		}
	}
	return nil
}

func (m *Model) openHistoryMatch(result historySearchResult, match toolhistory.Match) tea.Cmd {
	if m.state != stDone || result.search.Root != m.sessionRoot() || result.search.Workspace != m.wsRoot {
		return nil
	}
	snapshot, err := result.search.ReadSession(match.SessionID, result.query.Scope)
	if err != nil {
		m.chrome.Open("Unable to open session", []string{err.Error()})
		return nil
	}
	if match.ID < 1 || match.ID > len(snapshot.History) ||
		!strings.Contains(strings.ToLower(conversation.ArchivedText(snapshot.History[match.ID-1])), strings.ToLower(result.query.Query)) {
		m.chrome.Open("Unable to open session", []string{"The saved history changed. Search again."})
		return nil
	}
	dir := filepath.Join(result.search.Root, match.SessionID)
	title := conversation.ReadSessionTitle(dir)
	if title == "" {
		title = conversation.TitleFor(snapshot.History)
	}
	entry := sessionEntry{dir: dir, title: title, historyMatch: true, matchMessage: match.ID - 1}
	cmd, err := m.openSavedEntry(entry, snapshot)
	if err != nil {
		m.chrome.Open("Unable to open session", []string{err.Error()})
		return nil
	}
	m.chrome.Close()
	return cmd
}
