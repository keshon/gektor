package agent

import (
	tea "charm.land/bubbletea/v2"

	"github.com/keshon/gektor/internal/config"
)

type sessionsLoadedMsg struct {
	revision uint64
	root     string
	entries  []sessionEntry
	cache    map[string]cachedSession
	err      error
}

// Commands capture immutable inputs. Only Update accepts their results into UI state.
func (m *Model) refreshSessions() {
	m.sessionRevision++
	m.sessionsLoading = true
	if m.sessions != nil {
		m.sessions.loading = true
	}
	revision, root, cache, search := m.sessionRevision, m.sessionRoot(), m.sessionIndex, m.sessions != nil
	preferencePath := ""
	if m.application != nil {
		preferencePath = m.application.PreferencePath
	}
	m.pendingCommands = append(m.pendingCommands, m.workerCommand(func() tea.Msg {
		entries, index, err := scanSessions(root, cache, search)
		if search {
			labelSessionProfiles(entries, preferencePath)
		}
		return sessionsLoadedMsg{
			revision: revision,
			root:     root,
			entries:  entries,
			cache:    index,
			err:      err,
		}
	}))
}
func (m *Model) takeCommands() tea.Cmd {
	commands := m.pendingCommands
	m.pendingCommands = nil
	return tea.Batch(commands...)
}
func (m *Model) acceptSessions(msg sessionsLoadedMsg) {
	if msg.revision != m.sessionRevision || msg.root != m.sessionRoot() {
		return
	}
	m.sessionsLoading = false
	if msg.err != nil {
		if m.sessions != nil {
			m.sessions.loading = false
			m.sessions.flash = msg.err.Error()
		} else {
			m.appendBlock(errorBlock(msg.err.Error()))
		}
		return
	}
	m.savedSessions, m.sessionIndex = msg.entries, msg.cache
	if m.sessions != nil {
		m.sessions.replaceEntries(msg.entries)
		m.sessions.loading = false
	}
}

func scanSessions(root string, previous map[string]cachedSession, search bool) ([]sessionEntry, map[string]cachedSession, error) {
	summaries, cache, err := scanSavedSessions(root, previous, search)
	entries := make([]sessionEntry, 0, len(summaries))
	for _, summary := range summaries {
		e := sessionEntry{workspace: summary.Workspace, launchProfile: summary.LaunchProfile, id: summary.ID, dir: summary.Dir, title: summary.Title, pinned: summary.Pinned, msgs: summary.Msgs, updated: summary.Updated, status: summary.Status, mode: summary.Mode, preview: summary.Preview}
		for _, text := range summary.Search {
			e.search = append(e.search, sessionText{text: text.Text, message: text.Message, lower: text.lower})
		}
		entries = append(entries, e)
	}
	return entries, cache, err
}

func labelSessionProfiles(entries []sessionEntry, preferences string) {
	labels := map[string]string{}
	for i := range entries {
		path := entries[i].launchProfile
		if path == "" {
			continue
		}
		label, ok := labels[path]
		if !ok {
			profile, err := config.LoadLaunchProfile(path, preferences)
			label = "Missing profile"
			if err == nil {
				label = profile.LaunchLabel(path)
				if config.IsAutomaticLaunchProfile(path) {
					label = "Session only"
				}
			}
			labels[path] = label
		}
		entries[i].launchProfileLabel = label
	}
}

// sessionRoot is captured at construction and shared by scans and new sessions.
func (m *Model) sessionRoot() string { return m.sessionsRoot }
