package delegate

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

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
	return t.Start(ctx, agent.ToolCallID(ctx), assignment(ctx, in.Task), in.Role, in.Steps)
}

type ControlWorker struct {
	Control func(context.Context, agent.WorkerCommand) (string, error)
}

func (ControlWorker) Name() string         { return ControlWorkerName }
func (ControlWorker) Mode() agent.ToolMode { return agent.Exclusive }
func (ControlWorker) Description() string {
	return "Manage a read-only worker. list takes no other fields. message requires id and text. wait and cancel require only id. extend requires id and steps. Read the worker archive with history_read using delegate_call_id."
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
		"additionalProperties":false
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
	if err := validateWorkerCommand(in); err != nil {
		return "", err
	}
	return t.Control(ctx, in)
}

// Keep action constraints here so grammar-based backends receive a flat schema.
func validateWorkerCommand(in agent.WorkerCommand) error {
	switch in.Action {
	case "list":
		if in.ID != "" || in.Text != "" || in.Steps != 0 {
			return fmt.Errorf("list accepts only action")
		}
	case "message":
		if strings.TrimSpace(in.ID) == "" || strings.TrimSpace(in.Text) == "" || in.Steps != 0 {
			return fmt.Errorf("message requires id and text and accepts no steps")
		}
	case "wait", "cancel":
		if strings.TrimSpace(in.ID) == "" || in.Text != "" || in.Steps != 0 {
			return fmt.Errorf("%s requires only id", in.Action)
		}
	case "extend":
		if strings.TrimSpace(in.ID) == "" || in.Steps < 1 || in.Text != "" {
			return fmt.Errorf("extend requires id and positive steps and accepts no text")
		}
	default:
		return fmt.Errorf("unknown worker action %q", in.Action)
	}
	return nil
}
