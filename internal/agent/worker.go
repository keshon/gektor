package agent

import (
	"crypto/sha256"
	"fmt"
)

// WorkerCommand addresses a live or checkpointed worker in the parent run.
type WorkerCommand struct {
	Action string `json:"action"`
	ID     string `json:"id"`
	Text   string `json:"text"`
	Steps  int    `json:"steps"`
}

// WorkerID derives a worker address from the start call. The inspector can
// resolve the same address when it opens the saved parent transcript.
func WorkerID(callID string) string {
	key := sha256.Sum256([]byte(callID))
	return fmt.Sprintf("worker-%x", key[:8])
}
