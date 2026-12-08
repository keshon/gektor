package mcpmanager

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/keshon/gektor/internal/agent"
	"github.com/keshon/gektor/internal/tools/extension"
)

type managedProbe struct{ calls *int }

func TestDisconnectCancelsDiscoveryAndLeavesManagerReadable(t *testing.T) {
	m, err := New(t.TempDir(), t.TempDir(), t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	entered, cancelled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	source := &extension.Capability{ID: "slow", Load: func(ctx context.Context, _ func(string)) ([]agent.Tool, error) {
		close(entered)
		<-ctx.Done()
		close(cancelled)
		<-release
		return nil, ctx.Err()
	}}
	err = m.RegisterBundled(source)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	released := false
	defer func() {
		cancel()
		if !released {
			close(release)
		}
		m.Close()
	}()
	connect := make(chan error, 1)
	go func() { _, err := m.Connect(ctx, "slow"); connect <- err }()
	<-entered
	disconnected := make(chan error, 1)
	go func() { disconnected <- m.Disconnect("slow") }()
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("disconnect did not cancel discovery")
	}
	listed := make(chan struct{})
	go func() { m.List(); close(listed) }()
	select {
	case <-listed:
	case <-time.After(time.Second):
		t.Fatal("manager blocked while joining discovery")
	}
	select {
	case <-disconnected:
		t.Fatal("disconnect returned before discovery exited")
	default:
	}
	close(release)
	released = true
	if err := <-disconnected; err != nil {
		t.Fatal(err)
	}
	if err := <-connect; !errors.Is(err, context.Canceled) {
		t.Fatalf("discover error = %v", err)
	}
}

func (*managedProbe) Name() string        { return "managed_probe" }
func (*managedProbe) Description() string { return "fixture" }
func (*managedProbe) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`)
}
func (*managedProbe) Mode() agent.ToolMode { return agent.Exclusive }
func (p *managedProbe) Run(context.Context, json.RawMessage) (string, error) {
	*p.calls++
	return "done", nil
}

func TestManagedLifecycleIsUniform(t *testing.T) {
	for _, bundled := range []bool{false, true} {
		for _, onLoad := range []bool{false, true} {
			t.Run(managedCaseName(bundled, onLoad), func(t *testing.T) {
				root := t.TempDir()
				manager, err := New(filepath.Join(root, "mcp"), root, filepath.Join(root, "credentials"), nil)
				if err != nil {
					t.Fatal(err)
				}
				defer manager.Close()
				loads, calls, closes := 0, 0, 0
				source := &extension.Capability{ID: "service", Description: "Fixture service"}
				source.SetEager(onLoad)
				if bundled {
					err = manager.RegisterBundled(source)
				} else {
					err = manager.Save(Server{ID: "service", Description: "Fixture service", URL: "https://example.com/mcp", Enabled: true, OnLoad: onLoad})
					source = manager.sources["service"]
				}
				if err != nil {
					t.Fatal(err)
				}
				source.Load = func(context.Context, func(string)) ([]agent.Tool, error) {
					loads++
					return []agent.Tool{&managedProbe{calls: &calls}}, nil
				}
				source.Close = func() { closes++ }
				if _, err = manager.Connect(t.Context(), "service"); err != nil {
					t.Fatal(err)
				}
				if source.Eager() != onLoad || calls != 0 || loads != 1 {
					t.Fatal("connect changed exposure or called a tool")
				}
				a := &extension.Capabilities{Registry: agent.NewRegistry(), Sources: manager.Sources()}
				b := &extension.Capabilities{Registry: agent.NewRegistry(), Sources: manager.Sources()}
				if _, err = a.Enable(t.Context(), "service", nil); err != nil {
					t.Fatal(err)
				}
				if b.Registry.Has("managed_probe") || len(b.Save()) != 0 {
					t.Fatal("activation leaked across conversations")
				}
				if err = manager.Disconnect("service"); err != nil {
					t.Fatal(err)
				}
				if source.Eager() != onLoad {
					t.Fatal("disconnect changed exposure")
				}
				resumed := &extension.Capabilities{Registry: agent.NewRegistry(), Sources: manager.Sources()}
				if err = resumed.Restore(t.Context(), a.Save()); err != nil {
					t.Fatal(err)
				}
				if loads != 1 {
					t.Fatal("restore reconnected")
				}
				run := func() error {
					_, err := resumed.Registry.Run(t.Context(), "managed_probe", json.RawMessage(`{}`))
					return err
				}
				if err = run(); err != nil || loads != 2 || calls != 1 {
					t.Fatal("reconnect failed", err, loads, calls)
				}
				settings, err := manager.Get("service")
				if err != nil {
					t.Fatal(err)
				}
				settings.Enabled = false
				if err = manager.Configure(settings); err != nil {
					t.Fatal(err)
				}
				if err = run(); err == nil || loads != 2 || calls != 1 {
					t.Fatal("disabled wrapper executed", err)
				}
				settings.Enabled = true
				if err = manager.Configure(settings); err != nil {
					t.Fatal(err)
				}
				if manager.Sources()[0] != source {
					t.Fatal("toggle replaced the stable source")
				}
				if err = run(); err != nil || loads != 3 || calls != 2 {
					t.Fatal("reenable failed", err)
				}
				if bundled {
					if err = manager.Save(settings); err == nil {
						t.Fatal("bundled source overwritten")
					}
					if err = manager.Delete("service"); err == nil {
						t.Fatal("bundled source deleted")
					}
					if _, err = manager.Import([]byte(`{"mcpServers":{"service":{"url":"https://other.example/mcp"}}}`), true); err == nil {
						t.Fatal("import replaced bundle")
					}
					if _, err = os.Stat(filepath.Join(root, "mcp", "service.json")); !os.IsNotExist(err) {
						t.Fatal("bundle persisted raw definition", err)
					}
				} else {
					settings.URL = "https://other.example/mcp"
					if err = manager.Save(settings); err != nil {
						t.Fatal(err)
					}
					if err = run(); err == nil || calls != 2 || loads != 3 {
						t.Fatal("superseded adapter reconnected", err)
					}
				}
				if closes < 2 {
					t.Fatal("cleanup not called")
				}
			})
		}
	}
}

func managedCaseName(bundled, onLoad bool) string {
	origin, loading := "custom", "demand"
	if bundled {
		origin = "bundled"
	}
	if onLoad {
		loading = "load"
	}
	return origin + "/" + loading
}

func TestCloseJoinsRetiredAdapter(t *testing.T) {
	for _, action := range []string{"delete", "replace"} {
		t.Run(action, func(t *testing.T) {
			root := t.TempDir()
			manager, err := New(filepath.Join(root, "mcp"), root, filepath.Join(root, "credentials"), nil)
			if err != nil {
				t.Fatal(err)
			}
			server := Server{ID: "fixture", Description: "Fixture", URL: "https://example.com/mcp", Enabled: true}
			if err := manager.Save(server); err != nil {
				t.Fatal(err)
			}
			entered := make(chan struct{})
			release := make(chan struct{})
			released := sync.OnceFunc(func() { close(release) })
			defer released()
			manager.sources[server.ID].Close = func() {
				close(entered)
				<-release
			}

			retired := make(chan error, 1)
			go func() {
				if action == "delete" {
					retired <- manager.Delete(server.ID)
					return
				}
				server.URL = "https://example.com/replacement"
				retired <- manager.Save(server)
			}()
			select {
			case <-entered:
			case err := <-retired:
				t.Fatalf("retirement returned without closing adapter: %v", err)
			case <-time.After(time.Second):
				t.Fatal("adapter close did not start")
			}

			closed := make(chan struct{})
			go func() { manager.Close(); close(closed) }()
			select {
			case <-closed:
				t.Fatal("manager closed while a retired adapter was still draining")
			case <-time.After(50 * time.Millisecond):
			}

			released()
			if err := <-retired; err != nil {
				t.Fatal(err)
			}
			select {
			case <-closed:
			case <-time.After(time.Second):
				t.Fatal("manager did not close after its adapter drained")
			}
		})
	}
}

func TestBundledExposureCanBeReadDuringConfigure(t *testing.T) {
	root := t.TempDir()
	manager, err := New(filepath.Join(root, "mcp"), root, filepath.Join(root, "credentials"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	source := &extension.Capability{ID: "fixture"}
	if err := manager.RegisterBundled(source); err != nil {
		t.Fatal(err)
	}
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		for range 100 {
			source.Eager()
		}
	}()
	for i := range 100 {
		err = manager.Configure(Server{ID: source.ID, Enabled: true, OnLoad: i%2 == 1})
		if err != nil {
			break
		}
	}
	<-readerDone
	if err != nil || !source.Eager() {
		t.Fatal("final exposure was not published", err)
	}
}

func TestConnectKeepsStatusReadableAndExposureOnFailure(t *testing.T) {
	root := t.TempDir()
	manager, err := New(filepath.Join(root, "mcp"), root, filepath.Join(root, "credentials"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	started, release := make(chan struct{}), make(chan struct{})
	source := &extension.Capability{ID: "fixture", Load: func(ctx context.Context, _ func(string)) ([]agent.Tool, error) {
		close(started)
		select {
		case <-release:
			return nil, errors.New("unavailable")
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}}
	source.SetEager(true)
	if err = manager.RegisterBundled(source); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := manager.Connect(t.Context(), "fixture"); done <- err }()
	<-started
	readable := make(chan bool, 1)
	go func() {
		statuses := manager.List()
		readable <- source.Eager() && len(statuses) == 1 && statuses[0].State == "connecting"
	}()
	select {
	case ok := <-readable:
		if !ok {
			close(release)
			<-done
			t.Fatal("status or exposure changed during discovery")
		}
	case <-time.After(time.Second):
		close(release)
		<-done
		t.Fatal("status blocked behind preparation")
	}
	close(release)
	if err = <-done; err == nil {
		t.Fatal("missing connection failure")
	}
	status := manager.List()[0]
	if !source.Eager() || !status.OnLoad || status.State != "failed" || status.Error == "" {
		t.Fatal("failure changed exposure or lost diagnostic", status)
	}
}

func TestBundledRegistrationRejectsCollisions(t *testing.T) {
	root := t.TempDir()
	manager, err := New(filepath.Join(root, "mcp"), root, filepath.Join(root, "credentials"), []string{"reserved"})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	if err = manager.Save(Server{ID: "browser", Description: "Saved browser", URL: "https://example.com/mcp", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"browser", "BROWSER", "RESERVED", "native_browser"} {
		if err = manager.RegisterBundled(&extension.Capability{ID: id}); err == nil {
			t.Fatal("collision accepted", id)
		}
	}
}
