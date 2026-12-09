package agent

import (
	"github.com/keshon/gektor/internal/llm"
)

// acceptInputs folds drained steering into history and clears the state a
// new request invalidates: repeat signatures, observation diagnostics and
// the empty-finish retry all describe the turn that just ended.
func (a *Agent) acceptInputs(history []llm.Message, inputs []llm.Message, st *runState) []llm.Message {
	if len(inputs) == 0 {
		return history
	}
	history = append(history, inputs...)
	history = a.withSkillIndex(history, inputs)
	st.repeatSignature, st.repeatCount = "", 0
	st.observations, st.observationWarning = nil, false
	st.emptyFinishRetried = false
	a.saveState(history)
	for _, input := range inputs {
		if a.cfg.OnInput != nil {
			a.cfg.OnInput(input)
		}
	}
	return history
}
