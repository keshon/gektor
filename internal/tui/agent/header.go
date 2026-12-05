package agent

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/keshon/gektor/pkg/tui/screen"
)

func (m *Model) headerBadges() []screen.Badge {
	mode, activity := "ACT", "READY"
	if m.plan {
		mode = "PLAN"
	}
	switch m.state {
	case stRunning:
		phase := "WAIT"
		switch m.progress.Phase {
		case "prefill":
			phase = "READ"
		case "reasoning":
			phase = "THINK"
		case "generating":
			phase = "STREAM"
		case "tool_call", "tools":
			phase = "TOOLS"
		case "unary":
			phase = "REPLY"
		case "retry":
			phase = "RETRY"
			if m.progress.RetryReason == "rate_limit" || m.progress.RetryStatus == 429 {
				phase = "429 RETRY"
			}
			if ms := m.progress.RetryDelayMS; ms > 0 {
				remaining := time.Duration(ms)*time.Millisecond - time.Since(m.progressStarted)
				if remaining > 0 {
					phase += fmt.Sprintf(" %ds", (remaining-1)/time.Second+1)
				}
			}
		case "checkpoint":
			phase = "COMPACT"
		}
		if m.titleJob != nil && m.titleJob.cancel != nil && phase == "WAIT" {
			phase = "TITLE"
		}
		activity = m.activityLabel(phase)
	case stPermission, stAsk:
		activity = "WAIT"
	case stStopping:
		activity = "STOP"
	default:
		if m.runErr != nil {
			activity = "ERROR"
		}
	}
	if m.evaluation != nil {
		activity = m.activityLabel("EVAL")
	}
	ctx := kTokens(m.tokens)
	if m.tokensEst {
		ctx = "~" + ctx
	}
	if m.limit > 0 {
		ctx += "/"
		if m.contextEstimated {
			ctx += "~"
		}
		ctx += kTokens(m.limit)
		if m.contextWindow > m.limit {
			ctx += " · " + kTokens(m.contextWindow) + " model"
		}
	}
	width := m.transcript.Viewport.Width()
	if currentPalette().Modern {
		return m.composerBadges(mode, activity, ctx, width)
	}
	candidates := []screen.Badge{{ID: "mode", Label: mode}, {ID: "activity", Label: activity + "  " + ctx}}
	leftWidth := lipgloss.Width(mode) + lipgloss.Width(activity+"  "+ctx) + 4
	if m.approvals.FullAccess() {
		candidates = append(candidates, screen.Badge{ID: "access", Label: "AUTO"})
		leftWidth += 6
	}
	if m.steering {
		candidates = append(candidates, screen.Badge{ID: "steering", Label: "STEER"})
		leftWidth += 7
	}
	run := screen.Badge{ID: "run", Label: fmt.Sprintf("STEP %d/%s  %s", m.steps, m.stepBudget(), formatElapsed(m.elapsed))}
	runWidth := lipgloss.Width(run.Label) + 2
	showRun := leftWidth+runWidth <= width
	available := width - leftWidth - 2
	if showRun {
		available -= runWidth
	}
	if available >= 6 {
		candidates = append(candidates, screen.Badge{ID: "model", Label: m.modelBadgeLabel(available)})
	}
	if showRun {
		candidates = append(candidates, run)
	}
	x := 0
	for i := range candidates {
		if candidates[i].ID == "run" {
			x = width - runWidth
		}
		candidates[i].Start = x
		candidates[i].End = min(x+lipgloss.Width(candidates[i].Label)+2, width)
		x = candidates[i].End
	}
	return candidates
}

// Composer metadata prioritizes the selected mode and model, then live state.
func (m *Model) composerBadges(mode, activity, context string, width int) []screen.Badge {
	mode = strings.ToUpper(mode[:1]) + strings.ToLower(mode[1:])
	if m.state == stDone && m.runErr == nil && m.evaluation == nil {
		activity = ""
	}
	badges := []screen.Badge{{ID: "mode", Label: mode}}
	right := context
	if activity != "" {
		right = activity + "  " + context
	}
	available := width - lipgloss.Width(mode) - lipgloss.Width(right) - 6
	if m.approvals.FullAccess() {
		badges = append(badges, screen.Badge{ID: "access", Label: "AUTO"})
		available -= 6
	}
	if m.steering && available >= 13 {
		badges = append(badges, screen.Badge{ID: "steering", Label: "STEER"})
		available -= 7
	}
	spend := m.spendBadge()
	if spend != "" && available >= lipgloss.Width(spend)+14 {
		available -= lipgloss.Width(spend) + 2
	} else {
		spend = ""
	}
	if available >= 6 {
		badges = append(badges, screen.Badge{ID: "model", Label: m.modelBadgeLabel(available)})
	}
	if spend != "" {
		badges = append(badges, screen.Badge{ID: "spend", Label: spend})
	}
	badges = append(badges, screen.Badge{ID: "activity", Label: right})
	x := 0
	for i := range badges {
		if badges[i].ID == "activity" {
			x = max(x, width-lipgloss.Width(right)-2)
		}
		badges[i].Start = x
		badges[i].End = min(x+lipgloss.Width(badges[i].Label)+2, width)
		x = badges[i].End
	}
	return badges
}

func (m *Model) modelBadgeLabel(width int) string {
	prefix := ""
	if m.usage.transport != "" && width >= 6+len(m.usage.transport)+2 {
		prefix = m.usage.transport + "  "
	}
	model := strings.TrimSpace(cellLine(modelLabel(m.displayedModel()), width-len(prefix)))
	return prefix + model
}

func (m *Model) badgeLine(badges []screen.Badge) string {
	normal := lipgloss.NewStyle().Foreground(lipgloss.Color(themeColor(colorPopupText)))
	dim := m.styles.Dim
	if currentPalette().Modern {
		background := lipgloss.Color(themeColor(colorPopupBackground))
		normal = normal.Background(background)
		dim = dim.Background(background)
	}
	var out []string
	x := 0
	for _, b := range badges {
		out = append(out, normal.Render(strings.Repeat(" ", max(b.Start-x, 0))))
		x = b.End
		style := normal
		switch b.ID {
		case "model":
			if !m.usage.liveModel && (m.usage.last.Model != "" || m.usage.historical) {
				style = dim
			}
		case "access":
			style = m.styles.Warn
		case "steering":
			style = dim
		case "mode":
			style = style.Foreground(lipgloss.Color(themeColor(colorMode)))
		case "activity":
			color := colorReady
			if m.state != stDone || m.evaluation != nil {
				color = colorBusy
			}
			if m.runErr != nil {
				color = colorFailed
			}
			style = style.Foreground(lipgloss.Color(themeColor(color)))
		}
		if b.ID == "activity" {
			phase, context, hasPhase := strings.Cut(b.Label, "  ")
			if currentPalette().Modern && !hasPhase {
				phase, context = "", b.Label
			}
			contextStyle := normal
			if m.usage.historical {
				contextStyle = dim
			} else if m.limit > 0 && float64(m.tokens)/float64(m.limit) >= 0.95 {
				contextStyle = m.styles.Err
			} else if m.limit > 0 && float64(m.tokens)/float64(m.limit) >= 0.85 {
				contextStyle = m.styles.Warn
			}
			phaseText := style.Render(" "+m.paintActivity(phase)) + dim.Render("  ")
			if currentPalette().Modern && phase == "" {
				phaseText = " "
			}
			out = append(out, phaseText+contextStyle.Render(context+" "))
			continue
		}
		out = append(out, style.Render(" "+b.Label+" "))
	}
	return cellLine(strings.Join(out, ""), m.transcript.Viewport.Width())
}

func (m *Model) rawHeaderItems() []screen.MenuItem {
	if items := m.menuItems(m.chrome.Header.Menu); items != nil {
		return items
	}
	return m.badgeItems(m.chrome.Header.Menu)
}

func (m *Model) badgeItems(menu string) []screen.MenuItem {
	info := func(s string) screen.MenuItem { return screen.MenuItem{Text: s} }
	idle := m.state == stDone
	switch menu {
	case "steering":
		return []screen.MenuItem{{Text: "Skip pending tools", Command: "toggle-steering", Enabled: true}}
	case "mode":
		return []screen.MenuItem{{Text: "ACT   Execute changes with tools", Command: "/mode act", Enabled: idle}, {Text: "PLAN  Read-only exploration and planning", Command: "/mode plan", Enabled: idle}}
	case "activity":
		rows := []screen.MenuItem{info("State: " + m.statusWord()), info("Elapsed: " + formatElapsed(m.elapsed)), info(m.stepLine())}
		if m.progress.PromptTokens > 0 {
			rows = append(rows, info(fmt.Sprintf("Input: %s   Generated: %s", kTokens(m.progress.PromptTokens), kTokens(m.progress.CompletionTokens))))
			if m.progress.CachedTokens > 0 {
				rows = append(rows, info("Cached input: "+kTokens(m.progress.CachedTokens)))
			}
		}
		rows = append(rows, m.contextItems()...)
		if m.runErr != nil {
			rows = append(rows, info("Error: "+m.runErr.Error()), screen.MenuItem{Text: "Retry failed turn", Command: "/retry", Enabled: idle && m.retryRun != nil})
		}
		if m.busy() {
			rows = append(rows, screen.MenuItem{Text: "Stop run", Command: "stop", Enabled: m.state == stRunning})
		}
		return rows
	case "model":
		transport := "Request / response"
		if m.streaming {
			transport = "Streaming"
		}
		if m.usage.transport != "" {
			transport = m.usage.transport + " · " + transport
		}
		rows := []screen.MenuItem{info("Model: " + nonEmpty(m.displayedModel())), info("Backend: " + nonEmpty(m.backendKind)), info("Endpoint: " + nonEmpty(m.backendURL)), info("Transport: " + transport), info(fmt.Sprintf("Context budget: %d tokens", m.limit)), info(fmt.Sprintf("Response budget: %d tokens", m.responseCap))}
		if m.contextWindow > 0 {
			rows = append(rows, info(fmt.Sprintf("Model context limit: %d tokens", m.contextWindow)))
		} else if m.contextEstimated {
			rows = append(rows, info("Context budget is an estimate"))
		}
		if !m.usage.liveModel && m.usage.historical {
			rows = append(rows, info("Current backend model: "+nonEmpty(m.modelName)))
		}
		return rows
	case "context":
		return m.contextItems()
	case "run":
		rows := []screen.MenuItem{info(m.stepLine()), info("Elapsed: " + formatElapsed(m.elapsed)), info(fmt.Sprintf("Tools: %d   Files: %d", m.toolsUsed, len(m.filesTouched)))}
		if !m.firstToken.IsZero() {
			rows = append(rows, info("First token: "+formatElapsed(m.firstToken.Sub(m.started))))
		}
		return rows
	}
	return nil
}

func (m *Model) contextItems() []screen.MenuItem {
	info := func(s string) screen.MenuItem { return screen.MenuItem{Text: s} }
	idle := m.state == stDone
	rows := []screen.MenuItem{info("Context: " + strings.Replace(m.meter(), "ctx ", "", 1)), info("Source: " + nonEmpty(m.usage.source))}
	if !m.usage.at.IsZero() {
		rows = append(rows, info("Updated: "+m.usage.at.Format("15:04:05")))
	}
	if m.usage.last.Tokens > 0 {
		kind := "reported"
		if m.usage.last.Estimated {
			kind = "estimated"
		}
		rows = append(rows, info(fmt.Sprintf("Last request: %s tokens (%s)", kTokens(m.usage.last.Tokens), kind)), info("Request time: "+m.usage.last.At.Format("Jan 2 15:04:05")))
	}
	if m.usage.source == "Saved history estimate" {
		rows = append(rows, info("History estimate includes images; tool schemas are excluded."))
	}
	return append(rows, screen.MenuItem{Text: "Compact saved history…", Command: "compact-session", Enabled: idle && m.stateFile != ""})
}

func (m *Model) headerKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	command := m.chrome.HeaderKey(msg)
	if command == "quit" {
		return m.requestQuit()
	}
	if command == "interrupt" {
		m.quit = true
		m.cancel()
		return m, tea.Quit
	}
	if command != "" {
		return m.activateMenuAction(command)
	}
	return m, nil
}

func (m *Model) headerMouse(msg tea.MouseMsg) (bool, tea.Cmd) {
	handled, command := m.chrome.HeaderMouse(msg)
	if command != "" {
		_, cmd := m.activateMenuAction(command)
		return handled, cmd
	}
	return handled, nil
}
