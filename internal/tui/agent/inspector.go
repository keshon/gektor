package agent

import (
	"bytes"
	"encoding/json"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	runtimeagent "github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/conversation"
	"github.com/keshon/gektor/internal/tools/delegate"
	"github.com/keshon/gektor/pkg/tui/components/pane"
	"github.com/keshon/gektor/pkg/tui/components/popup"
	"github.com/keshon/gektor/pkg/tui/screen"
)

const inspectorSplitWidth = 100

type toolInspector struct {
	drag               scrollDrag
	callID             string
	focused, selecting bool
	expanded           bool
	selected           int
	pane               transcriptState
	children           map[string]*childTranscript
}

func (m *Model) inspectorVisible() bool {
	return m.inspector.callID != "" && m.chrome.DialogInfo().Kind == screen.NoDialog && m.sessions == nil && m.state != stPermission && m.state != stAsk
}
func (m *Model) mainWidth() int {
	return m.screenPanes(m.inspectorVisible()).Main.Width
}
func (m *Model) inspectorBlock() *block {
	for i := len(m.transcript.blocks) - 1; i >= 0; i-- {
		b := &m.transcript.blocks[i]
		if b.role == roleTool && b.callID == m.inspector.callID {
			return b
		}
	}
	return nil
}
func (m *Model) openInspector(index int) tea.Cmd {
	if index < 0 || index >= len(m.transcript.blocks) {
		return nil
	}
	b := m.transcript.blocks[index]
	if b.role != roleTool || b.callID == "" {
		return nil
	}
	if m.inspector.callID != b.callID {
		m.inspector.drag = scrollDrag{}
		m.inspector.pane = newTranscript()
		m.inspector.pane.compact = false
	}
	m.transcript.Follow = false
	m.inspector.callID = b.callID
	m.inspector.selected = index
	m.inspector.selecting = false
	m.inspector.focused = true
	m.fitColumns()
	m.fitBottom()
	m.refreshContent()
	m.refreshInspector()
	id := delegatedChildID(b)
	if id == "" {
		return nil
	}
	child := m.child(id)
	if child.loaded {
		return nil
	}
	parent, revision := m.stateFile, child.revision
	path := conversation.ChildStatePath(parent, id)
	if path == "" {
		child.notice = "No saved child history for this call."
		m.refreshInspector()
		return nil
	}
	return m.workerCommand(func() tea.Msg {
		snapshot, err := conversation.Load(path)
		return childLoadedMsg{parent: parent, callID: id, revision: revision, snapshot: snapshot, err: err}
	})
}

func delegatedChildID(b block) string {
	name, _, _ := strings.Cut(b.text, " ")
	switch name {
	case "delegate_task":
		return b.callID
	case delegate.StartWorkerName:
		return runtimeagent.WorkerID(b.callID)
	default:
		return ""
	}
}
func (m *Model) closeInspector() {
	m.inspector.drag = scrollDrag{}
	m.inspector.callID = ""
	m.inspector.expanded = false
	m.inspector.focused = false
	m.inspector.selecting = false
	m.fitColumns()
	m.fitBottom()
	m.refreshContent()
}
func (m *Model) refreshInspector() {
	b := m.inspectorBlock()
	if b == nil {
		return
	}
	width := m.screenPanes(true).Side.Width
	layout := m.panelGeometry(width, 1, true, false)
	pane := &m.inspector.pane
	pane.Viewport.SetWidth(max(layout.Body.Width, 1))
	pane.Viewport.SetHeight(max(layout.Body.Height, 1))
	pane.compact = false
	arguments := prettyToolArguments(b.text)
	if currentPalette().Modern {
		arguments = modernToolArguments(b.text)
	}
	pane.blocks = []block{resultBlock("Arguments\n" + arguments)}
	live, thinking := "", ""
	id := delegatedChildID(*b)
	if id != "" {
		child := m.child(id)
		blocks, _ := renderHistoryAt(child.history)
		for i := range blocks {
			if blocks[i].role == roleTool && blocks[i].open {
				blocks[i].result = child.output[blocks[i].callID]
			}
		}
		pane.blocks = append(pane.blocks, inspectionBlocks(blocks)...)
		if len(child.history) == 0 && b.result != "" {
			pane.blocks = append(pane.blocks, resultBlock("Returned result\n"+b.result))
		}
		if child.notice != "" {
			pane.blocks = append(pane.blocks, markerBlock(child.notice))
		}
		live, thinking = child.live, child.thinking
	} else if b.result != "" {
		pane.blocks = append(pane.blocks, resultBlock("Output\n"+b.result))
	}
	state := "Running"
	if b.returned {
		state = "Returned" + screen.Separator() + "awaiting result processing"
	}
	if !b.open {
		state = "Completed"
		if b.toolStatus == "skipped_for_input" {
			state = "Skipped for input"
		}
		if b.failed {
			state = "Failed"
		}
	}
	if id != "" {
		child := m.child(id)
		if child.status != "" {
			state = id + screen.Separator() + child.status
		}
		if child.phase != "" && (b.open || child.status == "running") {
			state += screen.Separator() + child.phase
		}
	}
	pane.blocks = append(pane.blocks, markerBlock(state))
	for i := range pane.blocks {
		pane.blocks[i].at = time.Time{}
	}
	pane.refresh(transcriptProps{modern: currentPalette().Modern, readingInset: 1, speaker: "Subagent", user: m.userName(), styles: m.styles, live: live, liveThink: thinking, hideNames: true, labels: false})
}

// String arguments stay literal so file content is readable without JSON escapes.
func modernToolArguments(text string) string {
	name, args, ok := strings.Cut(text, " ")
	if !ok {
		return text
	}
	var fields map[string]json.RawMessage
	err := json.Unmarshal([]byte(args), &fields)
	if err != nil || len(fields) == 0 {
		return prettyToolArguments(text)
	}
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	rows := []string{name}
	for _, key := range keys {
		raw := fields[key]
		value := ""
		if raw[0] == '"' {
			err = json.Unmarshal(raw, &value)
			if err != nil {
				return prettyToolArguments(text)
			}
		} else {
			var formatted bytes.Buffer
			err = json.Indent(&formatted, raw, "", "  ")
			if err != nil {
				return prettyToolArguments(text)
			}
			value = formatted.String()
		}
		rows = append(rows, key+"\n"+value)
	}
	return strings.Join(rows, "\n\n")
}

func prettyToolArguments(text string) string {
	name, args, ok := strings.Cut(text, " ")
	if !ok {
		return text
	}
	var raw bytes.Buffer
	if err := json.Indent(&raw, []byte(args), "", "  "); err != nil {
		return text
	}
	return name + "\n" + raw.String()
}
func inspectionBlocks(blocks []block) []block {
	out := make([]block, 0, len(blocks))
	for _, b := range blocks {
		if b.role == roleTool {
			out = append(out, resultBlock("Tool call\n"+prettyToolArguments(b.text)))
			if b.result != "" {
				out = append(out, resultBlock("Output\n"+b.result))
			}
		} else {
			switch b.role {
			case roleUser:
				b.text = "Task\n" + b.text
			case roleThink:
				b.text = "Reasoning\n" + b.text
			case roleAnswer:
				b.text = "Response\n" + b.text
			}
			out = append(out, b)
		}
	}
	return out
}
func (m *Model) composeInspector(content string) string {
	if !m.inspectorVisible() {
		return content
	}
	b := m.inspectorBlock()
	if b == nil {
		return content
	}
	name, _, _ := strings.Cut(b.text, " ")
	regions := m.screenPanes(true)
	width, left := regions.Side.Width, regions.Side.X
	heading := "Inspect / " + name
	shortcuts := []popup.Shortcut{{Key: "Esc", Action: "close"}, {Key: "Tab", Action: "parent"}, {Key: "↑↓", Action: "scroll"}}
	if left == 0 {
		shortcuts = []popup.Shortcut{{Key: "Esc", Action: "return to conversation"}, {Key: "↑↓", Action: "scroll"}}
	}
	shortcuts = append(shortcuts, popup.Shortcut{Key: "F11", Action: "expand"})
	hint := m.inspectionHints(width, shortcuts...)
	rows := m.inspectionRows(heading, hint, m.inspector.pane.View(), width, m.inspector.focused, true)
	base := strings.Split(content, "\n")
	for i, row := range rows {
		y := i + regions.Side.Y
		if y >= len(base) {
			break
		}
		if left == 0 {
			base[y] = cellLine(row, width)
		} else {
			base[y] = cellLine(ansi.Truncate(base[y], left, ""), left) + cellLine(row, width)
		}
	}
	return strings.Join(base, "\n")
}

// inspectionRows uses the same geometry as inspector scrolling and hit testing.
func (m *Model) inspectionRows(heading, hint, body string, width int, focused, close bool) []string {
	layout := m.panelGeometry(width, 1, close, false)
	rows := pane.Render(layout, heading, body, []string{hint}, m.paneStyles(), focused && !m.chrome.Header.Focused)
	if currentPalette().Modern && !currentPalette().Outlined {
		for i, row := range rows {
			rows[i] = screen.PaintSurface(row, themeColor(colorPopupBackground))
		}
	}
	return rows
}

func (m *Model) inspectionHints(width int, shortcuts ...popup.Shortcut) string {
	if currentPalette().Modern {
		return ""
	}
	inner := m.panelGeometry(width, 1, true, false).Footer.Width
	return popup.Shortcuts(inner, m.shortcutStyles(), shortcuts...)
}

func (m *Model) inspectorKey(msg tea.KeyPressMsg) (bool, tea.Cmd) {
	if m.chrome.DialogInfo().Kind != screen.NoDialog || m.sessions != nil || m.chrome.Header.Menu != "" || m.chrome.Header.Focused || m.state == stPermission || m.state == stAsk {
		return false, nil
	}
	key := msg.String()
	if key == "ctrl+c" || key == "ctrl+q" || (msg.Code >= tea.KeyF1 && msg.Code <= tea.KeyF10) {
		return false, nil
	}
	if key == "ctrl+t" {
		m.inspector.selecting = true
		m.inspector.focused = false
		m.selectTool(0)
		return true, nil
	}
	if m.inspector.selecting {
		switch key {
		case "esc", "tab":
			m.inspector.selecting = false
			m.refreshContent()
		case "up":
			m.selectTool(-1)
		case "down":
			m.selectTool(1)
		case "space":
			m.toggleHistoryBlock(m.inspector.selected)
			return true, nil
		case "enter":
			return true, m.openInspector(m.inspector.selected)
		}
		return true, nil
	}
	if !m.inspectorVisible() {
		return false, nil
	}
	if key == "f11" {
		m.inspector.drag = scrollDrag{}
		m.inspector.expanded = !m.inspector.expanded
		m.inspector.focused = true
		m.fitColumns()
		m.fitBottom()
		m.refreshContent()
		m.refreshInspector()
		return true, nil
	}
	if key == "tab" && !m.screenPanes(true).Covered {
		m.inspector.focused = !m.inspector.focused
		return true, nil
	}
	if !m.inspector.focused && !m.screenPanes(true).Covered {
		return false, nil
	}
	switch key {
	case "esc":
		m.closeInspector()
		return true, nil
	case "ctrl+c", "ctrl+q":
		return false, nil
	case "up", "down", "home", "end":
		v := &m.inspector.pane.Viewport
		switch key {
		case "up":
			v.SetYOffset(v.YOffset() - 1)
		case "down":
			v.SetYOffset(v.YOffset() + 1)
		case "home":
			v.GotoTop()
		case "end":
			v.GotoBottom()
		}
		m.inspector.pane.Follow = v.AtBottom()
		return true, nil
	case "pgup", "pgdown":
		return true, m.inspector.pane.Update(msg)
	}
	return true, nil
}
func (m *Model) selectTool(direction int) {
	indices := []int{}
	for i, b := range m.transcript.blocks {
		if b.role == roleTool && b.callID != "" {
			indices = append(indices, i)
		}
	}
	if len(indices) == 0 {
		m.inspector.selecting = false
		return
	}
	position := len(indices) - 1
	if direction != 0 {
		for j, index := range indices {
			if index == m.inspector.selected {
				position = j
				break
			}
		}
		position = max(0, min(position+direction, len(indices)-1))
	}
	m.inspector.selected = indices[position]
	m.refreshContent()
	for _, hit := range m.transcript.render.inlineTools {
		if hit.block == m.inspector.selected {
			m.transcript.Viewport.SetYOffset(m.transcript.PartOffset(hit.part) + hit.row)
			m.transcript.Follow = false
			return
		}
	}
	for part, index := range m.transcript.render.partBlocks {
		if index == m.inspector.selected {
			m.transcript.Viewport.SetYOffset(m.transcript.PartOffset(part))
			m.transcript.Follow = false
			break
		}
	}
}
func (m *Model) inspectorScrollbarMouse(msg tea.MouseMsg) bool {
	area := m.screenPanes(true).Side
	layout := m.panelGeometry(area.Width, 1, true, false)
	return viewportScrollbarMouse(&m.inspector.pane.Viewport, &m.inspector.pane.Follow, &m.inspector.drag,
		area.X+layout.Body.X+layout.Body.Width-1, area.Y+layout.Body.Y, msg)
}

func (m *Model) inspectorMouse(msg tea.MouseMsg) (bool, tea.Cmd) {
	mouse := msg.Mouse()
	area := m.screenPanes(true).Side
	layout := m.panelGeometry(area.Width, 1, true, false)
	if m.inspectorVisible() && area.Contains(mouse.X, mouse.Y) {
		if mouse.Button == tea.MouseLeft && isMouseClick(msg) {
			if layout.CloseHit.Contains(mouse.X-area.X, mouse.Y-area.Y) {
				m.closeInspector()
				return true, nil
			}
			m.inspector.focused = true
		}
		if m.inspectorScrollbarMouse(msg) {
			return true, nil
		}
		if mouse.Button == tea.MouseWheelUp || mouse.Button == tea.MouseWheelDown {
			if layout.Body.Contains(mouse.X-area.X, mouse.Y-area.Y) {
				return true, m.inspector.pane.Update(msg)
			}
		}
		return true, nil
	}
	if mouse.Button != tea.MouseLeft || !isMouseClick(msg) {
		return false, nil
	}
	m.inspector.focused = false
	m.inspector.selecting = false
	if mouse.Y < m.transcriptTop() || mouse.Y >= m.transcriptTop()+m.transcript.Viewport.Height() {
		return false, nil
	}
	row := mouse.Y - m.transcriptTop() + m.transcript.Viewport.YOffset()
	x := mouse.X - m.promptOffset()
	for _, hit := range m.transcript.render.inlineTools {
		if row == m.transcript.PartOffset(hit.part)+hit.row && x >= hit.start && x < hit.end && mouse.X != m.scrollbarX() {
			return true, m.openInspector(hit.block)
		}
	}
	for part, index := range m.transcript.render.partBlocks {
		hit, ok := m.transcript.render.toolHits[part]
		x := mouse.X - m.promptOffset()
		if ok && row == m.transcript.PartOffset(part)+hit.row && x >= hit.start && x < hit.end && mouse.X != m.scrollbarX() {
			return true, m.openInspector(index)
		}
	}
	return false, nil
}

// inspectorHint is outside the transcript, so keyboard selection is visible
// even when the selected tool's result occupies more than one screen.
func (m *Model) inspectorHint() string {
	if m.inspector.selecting && m.inspector.selected >= 0 && m.inspector.selected < len(m.transcript.blocks) {
		name, _, _ := strings.Cut(m.transcript.blocks[m.inspector.selected].text, " ")
		return m.controlHints(popup.Shortcut{Key: "Esc", Action: "composer"}, popup.Shortcut{Key: "Enter", Action: "inspect"}, popup.Shortcut{Key: "↑↓", Action: "tools"}) + "  Selected " + name
	}
	return ""
}
