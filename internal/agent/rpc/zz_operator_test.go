package rpc

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	toolbackground "github.com/keshon/gektor/internal/tools/background"
)

func TestOperatorSleeper(t *testing.T) {
	if os.Getenv("GEKTOR_TEST_SLEEPER") != "yes" {
		t.Skip("subprocess only")
	}
	fmt.Println("ready")
	time.Sleep(30 * time.Second)
}

func TestOperatorProcess(t *testing.T) {
	cfg := testServerConfig(t, &stubChat{})
	env := cfg.Run.Env
	defer env.Procs.StopAll()
	t.Setenv("GEKTOR_TEST_SLEEPER", "yes")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	args, err := json.Marshal(map[string]any{"program": exe, "args": []string{"-test.run=^TestOperatorSleeper$"}})
	if err != nil {
		t.Fatal(err)
	}
	start := toolbackground.StartProgram{WS: env.WS, Procs: env.Procs, SettleTime: 100 * time.Millisecond}
	_, err = start.Run(t.Context(), args)
	if err != nil {
		t.Fatal(err)
	}
	rows := requestResult(t, cfg, "process.list", nil)["result"].([]any)
	if len(rows) != 1 {
		t.Fatal(rows)
	}
	row := rows[0].(map[string]any)
	p := map[string]any{"id": row["ID"], "confirm": true}
	if requestResult(t, cfg, "process.stop", p)["error"] == nil {
		t.Fatal("accepted an unbound stop")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		response := requestResult(t, cfg, "process.inspect", p)
		details := response["result"].(map[string]any)
		if strings.Contains(details["output"].(string), "ready") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(details)
		}
		time.Sleep(50 * time.Millisecond)
	}
	p["started"] = row["Started"]
	if response := requestResult(t, cfg, "process.stop", p); response["error"] != nil {
		t.Fatal(response)
	}
	if !env.Procs.List()[0].Stopped {
		t.Fatal("still running")
	}
}

func TestOperatorPolicy(t *testing.T) {
	cfg := testServerConfig(t, &stubChat{})
	p := map[string]string{"tool": "read_file", "resource": "local.env"}
	reply := requestResult(t, cfg, "permission.check", p)
	if reply["result"].(map[string]any)["decision"] != "ask" {
		t.Fatal(reply)
	}
	if requestResult(t, cfg, "process.inspect", map[string]string{"id": "1234"})["error"] == nil {
		t.Fatal("accepted unknown ID")
	}
}

func TestMemoryWritesRequireConfirmationAndAct(t *testing.T) {
	cfg := testServerConfig(t, &stubChat{})
	cfg.Run.Env.MemoryDir = t.TempDir()
	params := map[string]any{"action": "save", "text": "remember this"}
	if requestResult(t, cfg, "memory.manage", params)["error"] == nil {
		t.Fatal("unconfirmed save")
	}
	params["confirm"] = true
	cfg.Run.Plan = true
	if requestResult(t, cfg, "memory.manage", params)["error"] == nil {
		t.Fatal("plan save")
	}
	cfg.Run.Plan = false
	if reply := requestResult(t, cfg, "memory.manage", params); reply["error"] != nil {
		t.Fatal(reply)
	}
}
