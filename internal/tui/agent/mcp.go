package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/keshon/gektor/internal/conversation"
	"github.com/keshon/gektor/internal/mcpmanager"
	"github.com/keshon/gektor/pkg/tui/components/form"
	"github.com/keshon/gektor/pkg/tui/components/table"
	"github.com/keshon/gektor/pkg/tui/screen"
)

type mcpActionMsg struct{ action, id string }
type mcpDoneMsg struct {
	id    string
	count int
	err   error
}

func (m *Model) queueMCP(action, id string) {
	m.pendingCommands = append(m.pendingCommands, func() tea.Msg { return mcpActionMsg{action, id} })
}
func (m *Model) openMCP() {
	if m.mcp == nil {
		m.chrome.Open("MCP servers", []string{"MCP management is unavailable in this launch."})
		return
	}
	if m.mcpBusy {
		m.chrome.Open("MCP servers", []string{"Connecting…"})
		return
	}
	view := m.chrome.NewTable()
	if m.mcpTable != (screen.TableID{}) {
		view = m.mcpTable
	}
	statuses := map[string]mcpmanager.Status{}
	rows := []table.Row{}
	for _, server := range m.mcp.List() {
		statuses[server.ID] = server
		state := "Disabled"
		if server.Enabled {
			state = "On demand"
		}
		if server.Enabled && server.OnLoad {
			state = "On load"
		}
		if server.Connected {
			state = "Connected"
		}
		if server.State == "connecting" {
			state = "Connecting"
		}
		if server.Error != "" {
			state = "Failed"
		}
		origin := "User-added"
		if server.Bundled {
			origin = "Bundled"
		}
		rows = append(rows, table.Row{ID: server.ID, Cells: []string{server.ID, state, origin, fmt.Sprint(server.Tools), server.Description}})
	}
	m.chrome.PresentDialog(screen.Dialog{Title: "MCP servers", Table: &screen.Table{State: view, Rows: rows,
		Columns:     []table.Column{{Label: "Server", Width: 14}, {Label: "Status", Width: 15}, {Label: "Origin", Width: 10, HideNarrow: true}, {Label: "Tools", Width: 5, HideNarrow: true}, {Label: "Description", HideNarrow: true}},
		Description: "More: Add, Paste JSON, Import file, Enable/Disable, Delete.",
	}})

	m.mcpTable = view
	m.mcpDialog = m.chrome.DialogID()
	m.chrome.SetTableActions(m.mcpDialog, m.mcpActions(view, statuses))
}

func (m *Model) handleMCPAction(a mcpActionMsg) tea.Cmd {
	if m.mcp == nil {
		return nil
	}
	if a.action == "list" && (m.chrome.DialogID() != (screen.DialogID{}) || m.state == stPermission || m.state == stAsk) {
		return nil
	}
	if m.mcpBusy {
		m.chrome.Open("MCP servers", []string{"Wait for the connection attempt to finish."})
		return nil
	}
	if a.action != "details" && a.action != "list" && (m.state != stDone || m.evaluation != nil) {
		m.chrome.Open("MCP servers", []string{"Finish or stop the agent turn before changing connections."})
		return nil
	}
	fail := func(e error) { m.chrome.Open("MCP servers", []string{e.Error()}) }
	switch a.action {
	case "list":
		m.openMCP()
	case "add", "edit":
		s := mcpmanager.Server{Enabled: true}
		if a.action == "edit" {
			var e error
			s, e = m.mcp.Get(a.id)
			if e != nil {
				fail(e)
				return nil
			}
		}
		for _, status := range m.mcp.List() {
			if status.ID == s.ID && status.Bundled {
				enabled, loading := "off", "on demand"
				if s.Enabled {
					enabled = "on"
				}
				if s.OnLoad {
					loading = "on load"
				}
				edit := screen.Form{
					Title:      "MCP / " + s.ID,
					Hint:       "Bundled integration. Changes apply to this launch; browser flags select its profile and channel.",
					ApplyLabel: "Apply",
					Choices:    map[string][]string{"enabled": {"on", "off"}, "loading": {"on demand", "on load"}},
					Fields: []form.Field{
						{Key: "enabled", Label: "Enabled", Value: enabled},
						{Key: "loading", Label: "Loading", Value: loading},
					},
				}
				browser := m.baseEnv.Browser
				cursorEditable := s.ID == "browser" && browser != nil && m.application != nil &&
					!browser.Headless && !browser.CursorExplicit
				if s.ID == "browser" && browser != nil {
					value := "off"
					if browser.CursorEnabled() {
						value = "on"
					}
					if browser.Headless {
						value = "off (headless)"
					} else if browser.CursorExplicit {
						value += " (launch flag)"
					}
					edit.Fields = append(edit.Fields, form.Field{
						Key: "cursor", Label: "Show automation cursor", Value: value, ReadOnly: !cursorEditable,
					})
					if cursorEditable {
						edit.Choices["cursor"] = []string{"on", "off"}
					}
				}
				m.openForm(edit, func(v map[string]string) error {
					if cursorEditable {
						previous := browser.CursorEnabled()
						next := v["cursor"] == "on"
						if next != previous {
							err := browser.SetCursorEnabled(next)
							if err != nil {
								return err
							}
							err = m.application.SaveBrowserCursor(next)
							if err != nil {
								return errors.Join(err, browser.SetCursorEnabled(previous))
							}
						}
					}
					s.Enabled = v["enabled"] == "on"
					s.OnLoad = v["loading"] == "on load"
					return m.mcp.Configure(s)
				})
				m.rememberReturn(dialogReturn{mcp: true, id: s.ID})
				return nil
			}
		}
		command, _ := json.Marshal(s.Command)
		refs, _ := json.Marshal(s.EnvRefs)
		enabled, loading := "on", "on demand"
		if !s.Enabled {
			enabled = "off"
		}
		if s.OnLoad {
			loading = "on load"
		}
		m.openForm(screen.Form{
			Title:      "MCP / " + a.action,
			Choices:    map[string][]string{"enabled": {"on", "off"}, "loading": {"on demand", "on load"}},
			Hint:       "Use a URL or a command array. Import JSON to add HTTP credentials.",
			ApplyLabel: "Save",
			Fields: []form.Field{
				{Key: "id", Label: "ID", Value: s.ID},
				{Key: "description", Label: "Description", Value: s.Description},
				{Key: "url", Label: "HTTP endpoint", Value: s.URL},
				{Key: "command", Label: "Command and arguments (JSON array)", Value: string(command)},
				{Key: "envrefs", Label: "Environment references (JSON object)", Value: string(refs)},
				{Key: "enabled", Label: "Enabled", Value: enabled},
				{Key: "loading", Label: "Loading", Value: loading},
			},
		}, func(v map[string]string) error {
			if a.action == "edit" && v["id"] != s.ID {
				return fmt.Errorf("server IDs cannot be renamed; add a new server")
			}
			if a.action == "add" {
				_, lookupErr := m.mcp.Get(v["id"])
				if lookupErr == nil {
					return fmt.Errorf("server already exists")
				}
			}

			next := s
			next.ID = v["id"]
			next.Description = v["description"]
			next.URL = v["url"]
			next.Enabled = v["enabled"] == "on"
			next.OnLoad = v["loading"] == "on load"
			if json.Unmarshal([]byte(v["command"]), &next.Command) != nil {
				return fmt.Errorf("command must be a JSON array")
			}
			if json.Unmarshal([]byte(v["envrefs"]), &next.EnvRefs) != nil {
				return fmt.Errorf("environment references must be a JSON object")
			}
			if next.URL != s.URL && len(s.HeaderRefs) > 0 {
				return fmt.Errorf("authenticated endpoint changes require importing a new server")
			}

			saveErr := m.mcp.Save(next)
			if saveErr != nil {
				return saveErr
			}
			return nil
		})
	case "import", "import-json":
		title := "Import MCP file"
		hint := "Select a JSON file containing mcpServers. Credentials are stored separately."
		field := form.Field{Key: "path", Label: "Configuration file"}
		if a.action == "import-json" {
			title = "Paste MCP configuration"
			hint = "Paste the JSON object containing mcpServers. Credentials are stored separately."
			field = form.Field{Key: "json", Label: "JSON configuration", Multiline: true}
		}
		m.openForm(screen.Form{
			Title:      title,
			Hint:       hint,
			ApplyLabel: "Import",
			Choices:    map[string][]string{"replace": {"off", "on"}},
			Fields: []form.Field{
				field,
				{Key: "replace", Label: "Replace existing servers", Value: "off"},
			},
		}, func(v map[string]string) error {
			raw := []byte(v["json"])
			if a.action == "import" {
				var e error
				raw, e = os.ReadFile(strings.Trim(v["path"], "\""))
				if e != nil {
					return e
				}
			}
			_, importErr := m.mcp.Import(raw, v["replace"] == "on")
			if importErr != nil {
				return importErr
			}
			return nil
		})
	case "delete":
		m.openForm(screen.Form{
			Title:         "Delete MCP / " + a.id,
			Hint:          "Remove this saved server and disconnect it.",
			ApplyLabel:    "Delete",
			Destructive:   true,
			StartOnCancel: true,
			Fields:        nil,
		}, func(_ map[string]string) error {
			deleteErr := m.mcp.Delete(a.id)
			if deleteErr != nil {
				return deleteErr
			}
			return nil
		})
	case "enable", "disable":
		s, e := m.mcp.Get(a.id)
		if e != nil {
			fail(e)
			return nil
		}
		s.Enabled = a.action == "enable"
		if e = m.mcp.Configure(s); e != nil {
			fail(e)
		} else {
			m.openMCP()
		}
	case "disconnect":
		if e := m.mcp.Disconnect(a.id); e != nil {
			fail(e)
		} else {
			m.openMCP()
		}
	case "connect", "reconnect":
		if a.action == "reconnect" {
			if e := m.mcp.Disconnect(a.id); e != nil {
				fail(e)
				return nil
			}
		}
		m.mcpBusy = true
		m.chrome.Open("MCP / "+a.id, []string{"Connecting and discovering tools…"})
		manager, base, id := m.mcp, m.base, a.id
		return m.workerCommand(func() tea.Msg {
			ctx, cancel := context.WithTimeout(base, 4*time.Minute)
			defer cancel()
			n, e := manager.Connect(ctx, id)
			return mcpDoneMsg{id, n, e}
		})
	case "details":
		for _, s := range m.mcp.List() {
			if s.ID == a.id {
				lines := []string{"Server: " + s.ID, "Description: " + s.Description, "Connection: " + s.State,
					fmt.Sprintf("Enabled: %t", s.Enabled), fmt.Sprintf("Tools: %d", s.Tools)}
				origin, loading := "User-added", "On demand"
				if s.Bundled {
					origin = "Bundled"
				}
				if s.OnLoad {
					loading = "On load"
				}
				activation := "No conversation attached"
				snapshot, loadErr := conversation.Load(m.stateFile)
				if loadErr == nil {
					activation = "Not loaded in saved conversation"
					for _, capability := range snapshot.Capabilities {
						if capability.ID == s.ID && !capability.Unloaded {
							activation = "Loaded in saved conversation"
						}
					}
				}
				lines = append(lines, "Origin: "+origin, "Loading: "+loading, "Tool status: "+activation)
				if s.Bundled {
					lines = append(lines, "Configuration: launch browser flags; connection and loading changes apply to this launch")
				}
				if s.URL != "" {
					lines = append(lines, "Endpoint: "+s.URL)
				}
				if len(s.Command) > 0 {
					lines = append(lines, "Command: "+strings.Join(s.Command, " "))
				}
				if s.Error != "" {
					lines = append(lines, "", "Connection error", s.Error)
				}
				if len(s.ToolNames) > 0 {
					lines = append(lines, "", "Available tools")
					lines = append(lines, s.ToolNames...)
				}
				m.chrome.Open("MCP / "+a.id, lines)
				break
			}
		}
	default:
		fail(fmt.Errorf("unknown MCP action %q", a.action))
	}
	if a.action != "list" && m.chrome.DialogID() != (screen.DialogID{}) && m.chrome.DialogID() != m.mcpDialog && !m.mcpBusy {
		m.rememberReturn(dialogReturn{mcp: true, id: a.id})
	}
	return nil
}

func (m *Model) mcpActions(view screen.TableID, statuses map[string]mcpmanager.Status) []table.Action {
	selected := m.chrome.TableSelection(view)
	status, exists := statuses[selected]
	idle := m.state == stDone && m.evaluation == nil && !m.mcpBusy
	connection, label := "connect", "Connect"
	if status.Connected {
		connection, label = "disconnect", "Disconnect"
	}
	toggle, toggleLabel := "enable", "Enable"
	if status.Enabled {
		toggle, toggleLabel = "disable", "Disable"
	}
	return []table.Action{
		{ID: "details", Label: "Details", Key: "enter", Enabled: exists},
		{ID: connection, Label: label, Key: "c", Enabled: exists && idle && (status.Enabled || status.Connected)},
		{ID: "edit", Label: "Edit", Key: "e", Enabled: exists && idle},
		{ID: toggle, Label: toggleLabel, Key: "t", Enabled: exists && idle, Overflow: true},
		{ID: "delete", Label: "Delete", Key: "delete", Enabled: exists && idle && !status.Bundled, Destructive: true, Overflow: true},
		{ID: "add", Label: "Add", Key: "a", Enabled: idle, Overflow: true},
		{ID: "import-json", Label: "Paste JSON", Key: "p", Enabled: idle, Overflow: true},
		{ID: "import", Label: "Import file", Key: "i", Enabled: idle, Overflow: true},
		{ID: "close", Label: "Close", Key: "esc", Enabled: true},
	}
}
