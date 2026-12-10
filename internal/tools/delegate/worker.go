package delegate

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/keshon/gektor/internal/agent"
)

const StartWorkerName = "delegate_start"
const ControlWorkerName = "delegate_control"

type StartWorker struct {
	Start func(ctx context.Context, callID, task, role string, steps int) (string, error)
}

func (StartWorker) Name() string         { return StartWorkerName }
func (StartWorker) Mode() agent.ToolMode { return agent.Exclusive }
func (StartWorker) Description() string {
	return "Start an independent read-only worker and return its ID immediately. Continue your own work, then use delegate_control to message it or collect findings. Use delegate_task for work that needs writes."
}
func (StartWorker) Schema() json.RawMessage {
	return json.RawMessage(`{
		"type":"object",
		"properties":{
			"task":{"type":"string","minLength":1,"maxLength":12000},
			"role":{"type":"string","maxLength":512},
			"steps":{"type":"integer","minimum":1,"description":"Initial model steps, including the final response. Omit for the configured default."}
		},
		"required":["task"],
		"additionalProperties":false
	}`)
}
func (t StartWorker) Run(ctx context.Context, args json.RawMessage) (string, error) {
	if t.Start == nil {
		return "", fmt.Errorf("live workers require a running session")
	}
	var in struct {
		Task  string `json:"task"`
		Role  string `json:"role"`
		Steps int    `json:"steps"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return "", err
	}
	return t.Start(ctx, agent.ToolCallID(ctx), in.Task, in.Role, in.Steps)
}

type ControlWorker struct {
	Control func(context.Context, agent.WorkerCommand) (string, error)
}

func (ControlWorker) Name() string         { return ControlWorkerName }
func (ControlWorker) Mode() agent.ToolMode { return agent.Exclusive }
func (ControlWorker) Description() string {
	return "Manage a read-only worker. list shows workers. message queues text for a running worker. wait collects its result or checkpoint. extend grants a checkpoint steps within the configured ceiling. cancel stops work. Supply its ID except for list. Read its archive with history_read using delegate_call_id."
}
func (ControlWorker) Schema() json.RawMessage {
	return json.RawMessage(`{
		"type":"object",
		"properties":{
			"action":{"type":"string","enum":["list","message","wait","extend","cancel"]},
			"id":{"type":"string","minLength":1},
			"text":{"type":"string","minLength":1,"maxLength":6000},
			"steps":{"type":"integer","minimum":1}
		},
		"required":["action"],
		"additionalProperties":false,
		"oneOf":[
			{"properties":{"action":{"const":"list"},"id":false,"text":false,"steps":false}},
			{"properties":{"action":{"const":"message"},"steps":false},"required":["id","text"]},
			{"properties":{"action":{"enum":["wait","cancel"]},"text":false,"steps":false},"required":["id"]},
			{"properties":{"action":{"const":"extend"},"text":false},"required":["id","steps"]}
		]
	}`)
}
func (t ControlWorker) Run(ctx context.Context, args json.RawMessage) (string, error) {
	if t.Control == nil {
		return "", fmt.Errorf("live workers require a running session")
	}
	var in agent.WorkerCommand
	if err := json.Unmarshal(args, &in); err != nil {
		return "", err
	}
	return t.Control(ctx, in)
}
