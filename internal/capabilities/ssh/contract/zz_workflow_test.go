package contract_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	capnodes "github.com/keshon/gektor/internal/capabilities/nodes"
	"github.com/keshon/gektor/internal/capabilities/ssh"
	"github.com/keshon/gektor/internal/workflow"
	"github.com/keshon/gektor/internal/workflow/service"
	"github.com/keshon/gektor/internal/workflow/store"
	"github.com/keshon/gektor/internal/workspace"
	gossh "golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

func serveWorkflowSSH(t *testing.T, status uint32) (ssh.Profile, *atomic.Int32) {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := gossh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	config := &gossh.ServerConfig{PasswordCallback: func(meta gossh.ConnMetadata, password []byte) (*gossh.Permissions, error) {
		if meta.User() != "tester" || string(password) != "fixture-private-value" {
			return nil, fmt.Errorf("invalid credentials")
		}
		return nil, nil
	}}
	config.AddHostKey(signer)

	var calls atomic.Int32
	var mu sync.Mutex
	var active net.Conn
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			socket, acceptErr := listener.Accept()
			if acceptErr != nil {
				return
			}
			mu.Lock()
			active = socket
			mu.Unlock()
			// Bound a broken fixture handshake so cleanup always joins its owner.
			socket.SetDeadline(time.Now().Add(5 * time.Second))
			connection, channels, requests, handshakeErr := gossh.NewServerConn(socket, config)
			if handshakeErr != nil {
				socket.Close()
				continue
			}
			requestsDone := make(chan struct{})
			go func() { gossh.DiscardRequests(requests); close(requestsDone) }()
			for incoming := range channels {
				channel, pending, channelErr := incoming.Accept()
				if channelErr != nil {
					continue
				}
				for request := range pending {
					if request.Type != "exec" {
						request.Reply(false, nil)
						continue
					}
					calls.Add(1)
					request.Reply(true, nil)
					io.WriteString(channel, "fixture disk report")
					channel.SendRequest("exit-status", false, gossh.Marshal(struct{ Status uint32 }{status}))
					break
				}
				channel.Close()
			}
			connection.Close()
			<-requestsDone
		}
	}()

	t.Cleanup(func() {
		listener.Close()
		mu.Lock()
		if active != nil {
			active.Close()
		}
		mu.Unlock()
		<-done
	})

	host, portText, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}

	trust := filepath.Join(t.TempDir(), "known_hosts")
	err = os.WriteFile(trust, []byte(knownhosts.Line([]string{listener.Addr().String()}, signer.PublicKey())+"\n"), 0600)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GEKTOR_WORKFLOW_SSH_FIXTURE", "fixture-private-value")
	return ssh.Profile{Host: host, Port: port, User: "tester", KnownHosts: trust, PasswordEnv: "GEKTOR_WORKFLOW_SSH_FIXTURE"}, &calls
}

func TestSSHWorkflowReviewRestartsWithoutReplayingCompletedCommands(t *testing.T) {
	for _, mode := range []string{"continue", "rebind", "revoke"} {
		t.Run(mode, func(t *testing.T) {
			profile, calls := serveWorkflowSSH(t, 0)
			ws, err := workspace.New(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer ws.Close()
			profiles := ssh.Profiles{Path: filepath.Join(t.TempDir(), "ssh.json")}
			err = profiles.Save(map[string]ssh.Profile{"fixture": profile})
			if err != nil {
				t.Fatal(err)
			}
			binding, err := profiles.Inspect("fixture")
			if err != nil {
				t.Fatal(err)
			}
			storeDir := t.TempDir()
			newService := func() service.Service {
				client := ssh.New(ssh.Config{Workspace: ws, ProfilesPath: profiles.Path})
				registry, registryErr := workflow.NewRegistry(capnodes.SSHDefinitions(client, nil)...)
				if registryErr != nil {
					t.Fatal(registryErr)
				}
				return service.Service{WS: ws, StoreDir: storeDir, Registry: registry, AuthorizeResource: func(context.Context, string, string, json.RawMessage) error { return nil }}
			}
			args, err := json.Marshal(ssh.ExecRequest{Connection: "fixture", ConnectionRevision: binding.Revision, Command: "df -h"})
			if err != nil {
				t.Fatal(err)
			}
			recipe := workflow.Definition{Version: 4, Name: "SSH acceptance", Steps: []workflow.Step{
				{ID: "before", Tool: "ssh_exec", Args: args},
				{ID: "after", Tool: "ssh_exec", Args: args, DependsOn: []string{"before"}, Review: true},
			}}
			raw, err := json.Marshal(recipe)
			if err != nil {
				t.Fatal(err)
			}
			first := newService()
			out, err := first.RunSource(t.Context(), raw, "ssh.json", nil)
			if err != nil || calls.Load() != 1 || out.Status != "waiting_review" {
				t.Fatal(out, err, calls.Load())
			}
			summary := out
			switch mode {
			case "rebind":
				profile.User = "changed"
				err = profiles.Save(map[string]ssh.Profile{"fixture": profile})
			case "revoke":
				err = profiles.Revoke("fixture")
			}
			if err != nil {
				t.Fatal(err)
			}

			restarted := newService()
			out, err = restarted.Review(t.Context(), summary.RunID, "after", true)
			if (err == nil) != (mode == "continue") {
				t.Fatal(out, err)
			}
			expected := int32(1)
			if mode == "continue" {
				expected = 2
			}
			if calls.Load() != expected {
				t.Fatal("completed command replayed or invalid binding used", calls.Load())
			}
			db, err := store.OpenStore(storeDir, ws.Root())
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			state, err := db.Run(summary.RunID)
			if err != nil {
				t.Fatal(err)
			}
			if state.Record.Steps[0].Status != "completed" {
				t.Fatal("lost completed effect")
			}
			checkpoint, err := json.Marshal(state.Record)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(checkpoint), "fixture-private-value") {
				t.Fatal("secret retained in checkpoint")
			}
		})
	}
}

func TestSSHWorkflowFailureRouting(t *testing.T) {
	profile, calls := serveWorkflowSSH(t, 7)
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	profiles := ssh.Profiles{Path: filepath.Join(t.TempDir(), "ssh.json")}
	client := ssh.New(ssh.Config{Workspace: ws, ProfilesPath: profiles.Path})
	var notified string
	allowFile := func(context.Context, string, string) error { return nil }
	nodes := append(capnodes.SSHDefinitions(client, allowFile), workflow.Node{
		Name: "notify", Version: 1, InputSchema: json.RawMessage(`{"type":"object"}`),
		Resources: func(json.RawMessage) ([]string, error) { return nil, nil },
		Execute: func(_ context.Context, raw json.RawMessage) (string, error) {
			var in struct{ Code, Message string }
			if err := json.Unmarshal(raw, &in); err != nil {
				return "", err
			}
			if in.Message == "" || strings.Contains(in.Message, "fixture-private-value") {
				return "", fmt.Errorf("unsafe failure message")
			}
			notified += in.Code
			return `{}`, nil
		},
	})
	registry, err := workflow.NewRegistry(nodes...)
	if err != nil {
		t.Fatal(err)
	}
	svc := service.Service{WS: ws, Registry: registry, StoreDir: t.TempDir(), AuthorizeResource: func(context.Context, string, string, json.RawMessage) error { return nil }}
	for _, tc := range []struct{ name, code string }{
		{"exit", "ssh_exit"},
		{"auth", ""},
		{"refused", "ssh_connect_failed"},
		{"ssh_upload", "ssh_connect_failed"},
		{"ssh_download", "ssh_connect_failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := profile
			tool, fields := "ssh_exec", `"command":"backup"`
			switch tc.name {
			case "auth":
				p.User = "unknown"
			case "ssh_upload", "ssh_download":
				tool, fields = tc.name, `"local_path":"local.txt","remote_path":"/remote.txt"`
				fallthrough
			case "refused":
				listener, err := net.Listen("tcp", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				p.Port = listener.Addr().(*net.TCPAddr).Port
				listener.Close()
			}
			if err := profiles.Save(map[string]ssh.Profile{"fixture": p}); err != nil {
				t.Fatal(err)
			}
			binding, err := profiles.Inspect("fixture")
			if err != nil {
				t.Fatal(err)
			}
			source := fmt.Sprintf(`{"version":4,"name":"SSH","steps":[
 {"id":"backup","tool":"%s","args":{%s,"connection":"fixture","connection_revision":"%s"}},
 {"id":"report","tool":"notify","on_failure":"backup","args":{"code":{"$step":"backup","pointer":"/error/code"},"message":{"$step":"backup","pointer":"/error/message"}}}]}`, tool, fields, binding.Revision)
			notified = ""
			out, err := svc.RunSource(t.Context(), []byte(source), "backup.json", nil)
			if err == nil || out.Status != "failed" || notified != tc.code || strings.Contains(err.Error(), "fixture-private-value") {
				t.Fatalf("status=%s notification=%q err=%v", out.Status, notified, err)
			}
		})
	}
	if calls.Load() != 1 {
		t.Fatalf("commands executed: %d", calls.Load())
	}
}
