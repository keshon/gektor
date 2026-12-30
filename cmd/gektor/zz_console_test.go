package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/permission"
	"github.com/keshon/gektor/internal/workspace"
)

func TestPermissionGateSessionScopeAndIsolation(t *testing.T) {
	for _, answer := range []string{"y", "a", "always"} {
		t.Run(answer, func(t *testing.T) {
			prompts := 0
			suspend := func(ctx context.Context, req agent.SuspendRequest) (agent.SuspendReply, error) {
				prompts++
				if !strings.Contains(req.Prompt, `Allow for this session on "ssh://root@host:22"`) {
					t.Fatalf("missing exact session target: %s", req.Prompt)
				}
				return agent.SuspendReply{Answer: answer}, nil
			}
			gate := permissionGateContext(false, suspend, nil)
			for _, command := range []string{"df -h", "ls /opt"} {
				effect, err := gate(t.Context(), "ssh_exec", "ssh://root@host:22 "+command, json.RawMessage(`{}`))
				if err != nil || effect != permission.Allow {
					t.Fatalf("%v, %v", effect, err)
				}
			}
			want := 1
			if answer == "y" {
				want = 2
			}
			if prompts != want {
				t.Fatalf("prompts = %d, want %d", prompts, want)
			}

			fresh := permissionGateContext(false, suspend, nil)
			_, err := fresh(t.Context(), "ssh_exec", "ssh://root@host:22 df -h", nil)
			if err != nil {
				t.Fatal(err)
			}
			if prompts != want+1 {
				t.Fatal("new session reused old grant")
			}
		})
	}
}

func TestPermissionAutoDenyNeverPrompts(t *testing.T) {
	gate := permissionGateContext(true, nil, nil)
	effect, err := gate(t.Context(), "ssh_exec", "ssh://root@host:22 df -h", nil)
	if err != nil || effect != permission.Deny {
		t.Fatalf("%v, %v", effect, err)
	}
}

func TestCancelledPermissionDoesNotRememberGrant(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	prompts := 0
	suspend := func(ctx context.Context, req agent.SuspendRequest) (agent.SuspendReply, error) {
		prompts++
		cancel()
		return agent.SuspendReply{Answer: "a"}, nil
	}
	gate := permissionGateContext(false, suspend, nil)
	effect, err := gate(ctx, "ssh_exec", "ssh://root@host:22 df -h", nil)
	if err == nil || effect != permission.Deny {
		t.Fatalf("cancelled approval = %v, %v", effect, err)
	}
	_, err = gate(t.Context(), "ssh_exec", "ssh://root@host:22 df -h", nil)
	if err != nil {
		t.Fatal(err)
	}
	if prompts != 2 {
		t.Fatal("cancelled grant was remembered")
	}
}

func TestPermissionRejectsChangedProposal(t *testing.T) {
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	suspend := func(_ context.Context, req agent.SuspendRequest) (agent.SuspendReply, error) {
		if !strings.Contains(req.Proposal, "+new") {
			t.Fatalf("missing proposal %q", req.Proposal)
		}
		err := os.WriteFile(filepath.Join(ws.Root(), "a.txt"), []byte("external"), 0600)
		return agent.SuspendReply{Answer: "y"}, err
	}
	gate := permissionGateContext(false, suspend, ws)
	effect, _ := gate(t.Context(), "write_file", "a.txt", json.RawMessage(`{"path":"a.txt","content":"new"}`))
	if effect != permission.Deny {
		t.Fatal("stale proposal allowed")
	}
}

func TestAskRulePriority(t *testing.T) {
	policy := buildPolicy("patch_file=*", "patch_file=*", "patch_file=protected.go")
	if policy.Evaluate("patch_file", "cmd/app/main.go") != permission.Ask || policy.Evaluate("patch_file", "protected.go") != permission.Deny {
		t.Fatal("ask must override allow and preserve deny")
	}
	if policy.Evaluate("write_file", "main.go") != permission.Allow {
		t.Fatal("unrelated defaults changed")
	}
}
