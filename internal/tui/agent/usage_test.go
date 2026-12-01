package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/keshon/gektor/internal/config"
	"github.com/keshon/gektor/internal/llm"
	"github.com/keshon/gektor/pkg/tui/screen"
)

func TestSessionUsageDoesNotChangeConversationLayout(t *testing.T) {
	defer screen.SetModern(false)
	for _, style := range []string{"commander", "modern"} {
		t.Run(style, func(t *testing.T) {
			for _, width := range []int{40, 100} {
				m := sizeModelTo(t, testModel(), width, 24)
				m.state = stDone
				m.applyAppearance(config.Appearance{Style: style})
				before := m.testView()
				m.setUsageBudget("100")

				ctx := llm.WithSessionUsage(context.Background(), m.activeUsage())
				_, err := llm.MeasureCall(ctx, func() (llm.ChatResponse, error) {
					return llm.ChatResponse{Usage: llm.Usage{PromptTokens: 12, CompletionTokens: 3, CachedTokens: 5}}, nil
				})
				if err != nil {
					t.Fatal(err)
				}

				after := m.testView()
				if before.Content != after.Content {
					t.Fatalf("session accounting changed the idle screen at width %d", width)
				}
				if before.Cursor == nil || after.Cursor == nil || before.Cursor.X != after.Cursor.X || before.Cursor.Y != after.Cursor.Y {
					t.Fatalf("session accounting moved the composer cursor at width %d", width)
				}

				m.backendKind = "chatgpt"
				m.openUsage()
				dialog := ansi.Strip(m.testView().Content)
				for _, row := range []string{"Backend   chatgpt", "Attempts  1", "Input     12 tokens (5 cached)", "Output    3 tokens", "Budget    15 / 100", "Billing   ChatGPT → Usage"} {
					if !strings.Contains(dialog, row) {
						t.Errorf("width %d missing dialog row %q\n%s", width, row, dialog)
					}
				}
			}
		})
	}
}
