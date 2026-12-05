package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/keshon/gektor/internal/llm"
)

// DefaultMaxQuestions bounds ask_user rounds for a run.
const DefaultMaxQuestions = 3

// Asker is the ask_user budget for one run. Run and Resume share it so a
// follow-up does not get a fresh allowance; two call sites once kept separate
// counters with the same limit written twice.
type Asker struct {
	mu   sync.Mutex
	max  int
	used int
}

// NewAsker returns a budget of max questions. Zero takes
// DefaultMaxQuestions.
func NewAsker(max int) *Asker {
	if max <= 0 {
		max = DefaultMaxQuestions
	}
	return &Asker{max: max}
}

// Ask builds the ask_user implementation around a suspender. decorate may
// rewrite the prompt before it suspends; nil sends it unchanged. Over budget
// it tells the model to decide instead of asking again.
func (a *Asker) Ask(suspend Suspender, decorate func(question string) string) func(context.Context, string) (string, error) {
	return func(ctx context.Context, question string) (string, error) {
		a.mu.Lock()
		a.used++
		used := a.used
		a.mu.Unlock()
		if used > a.max {
			return "", fmt.Errorf("ask_user: clarifying question limit (%d) reached — "+
				"make a decision and proceed with a stated assumption", a.max)
		}
		prompt := question
		if decorate != nil {
			prompt = decorate(question)
		}
		reply, err := suspend(ctx, SuspendRequest{Kind: SuspendAsk, Prompt: prompt})
		if err != nil {
			return "", err
		}
		return reply.Answer, nil
	}
}

// Used reports how many questions have been spent.
func (a *Asker) Used() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.used
}

// PausedOnQuestion reports an unanswered question at the end of history. A nil
// registry falls back to matching a "question" argument, which is all a caller
// reading a saved session off disk can do.
func PausedOnQuestion(reg *Registry, history []llm.Message) (callID string, question string, ok bool) {
	if len(history) == 0 {
		return "", "", false
	}
	last := history[len(history)-1]
	if last.Role != llm.RoleAssistant {
		return "", "", false
	}
	q := reg.Questioner()
	for _, tc := range last.ToolCalls {
		if q != nil {
			if tc.Name == q.Name() {
				return tc.ID, q.Question(tc.Arguments), true
			}
			continue
		}
		var args struct {
			Question string `json:"question"`
		}
		if json.Unmarshal(tc.Arguments, &args) == nil && strings.TrimSpace(args.Question) != "" {
			return tc.ID, strings.TrimSpace(args.Question), true
		}
	}
	return "", "", false
}
