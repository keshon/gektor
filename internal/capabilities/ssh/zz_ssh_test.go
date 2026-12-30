package ssh

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"errors"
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

	"github.com/keshon/gektor/internal/credentials"
	"github.com/keshon/gektor/internal/workspace"
	"github.com/pkg/sftp"
	gossh "golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

type testServer struct {
	address  string
	signer   gossh.Signer
	private  ed25519.PrivateKey
	calls    atomic.Int32
	channels atomic.Int32
}

func serveSSH(t *testing.T) *testServer {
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
	server := &testServer{address: listener.Addr().String(), signer: signer, private: key}
	config := &gossh.ServerConfig{
		PasswordCallback: func(meta gossh.ConnMetadata, password []byte) (*gossh.Permissions, error) {
			if meta.User() != "tester" || string(password) != "test-secret" {
				return nil, fmt.Errorf("bad credentials")
			}
			return nil, nil
		},
		PublicKeyCallback: func(meta gossh.ConnMetadata, public gossh.PublicKey) (*gossh.Permissions, error) {
			if string(public.Marshal()) != string(signer.PublicKey().Marshal()) {
				return nil, fmt.Errorf("bad key")
			}
			return nil, nil
		},
	}
	config.AddHostKey(signer)
	handlers := sftp.InMemHandler()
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
			server.calls.Add(1)
			mu.Lock()
			active = socket
			mu.Unlock()
			serveConnection(socket, config, handlers, &server.channels)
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
	return server
}

func serveConnection(socket net.Conn, config *gossh.ServerConfig, handlers sftp.Handlers, opened *atomic.Int32) {
	defer socket.Close()
	connection, channels, requests, err := gossh.NewServerConn(socket, config)
	if err != nil {
		return
	}
	defer connection.Close()
	requestsDone := make(chan struct{})
	go func() { gossh.DiscardRequests(requests); close(requestsDone) }()
	defer func() { connection.Close(); <-requestsDone }()
	for incoming := range channels {
		opened.Add(1)
		channel, reqs, acceptErr := incoming.Accept()
		if acceptErr != nil {
			continue
		}
		serveChannel(channel, reqs, handlers)
	}
}

func serveChannel(channel gossh.Channel, requests <-chan *gossh.Request, handlers sftp.Handlers) {
	defer channel.Close()
	for request := range requests {
		switch request.Type {
		case "subsystem":
			var subsystem struct{ Name string }
			err := gossh.Unmarshal(request.Payload, &subsystem)
			if err != nil || subsystem.Name != "sftp" {
				request.Reply(false, nil)
				continue
			}
			request.Reply(true, nil)
			server := sftp.NewRequestServer(channel, handlers)
			server.Serve()
			server.Close()
			return
		case "exec":
			var command struct{ Command string }
			err := gossh.Unmarshal(request.Payload, &command)
			if err != nil {
				request.Reply(false, nil)
				continue
			}
			request.Reply(true, nil)
			status := uint32(0)
			switch command.Command {
			case "fail":
				io.WriteString(channel.Stderr(), "problem test-secret")
				status = 7
			case "exact_limit":
				io.WriteString(channel, strings.Repeat("x", MaxOutputBytes))
			case "flood":
				io.WriteString(channel, strings.Repeat("x", MaxOutputBytes-4)+"test-secret")
			case "flood_stderr":
				io.WriteString(channel.Stderr(), strings.Repeat("x", MaxOutputBytes-4)+"test-secret")
			case "interrupt":
				io.WriteString(channel, "prefix test-")
				io.WriteString(channel.Stderr(), "problem test-")
				return
			case "wait":
				io.WriteString(channel, "prefix test-")
				io.WriteString(channel.Stderr(), "problem test-")
				for range requests {
				}
				return
			default:
				io.WriteString(channel, "hello test-secret")
			}
			channel.SendRequest("exit-status", false, gossh.Marshal(struct{ Status uint32 }{status}))
			return
		default:
			request.Reply(false, nil)
		}
	}
}

func testService(t *testing.T, server *testServer) (*Service, string) {
	t.Helper()
	t.Setenv("GEKTOR_TEST_SSH_PASSWORD", "test-secret")
	dir := t.TempDir()
	known := filepath.Join(dir, "known_hosts")
	err := os.WriteFile(known, []byte(knownhosts.Line([]string{server.address}, server.signer.PublicKey())+"\n"), 0600)
	if err != nil {
		t.Fatal(err)
	}
	host, portText, err := net.SplitHostPort(server.address)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}
	profiles := map[string]Profile{"test": {Host: host, Port: port, User: "tester", KnownHosts: known, PasswordEnv: "GEKTOR_TEST_SSH_PASSWORD"}}
	content, err := json.Marshal(profiles)
	if err != nil {
		t.Fatal(err)
	}
	filename := filepath.Join(dir, "ssh.json")
	err = os.WriteFile(filename, content, 0600)
	if err != nil {
		t.Fatal(err)
	}
	ws, err := workspace.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ws.Close() })
	return New(Config{Workspace: ws, ProfilesPath: filename}), filename
}

func testProfile(t *testing.T, service *Service, name string) Profile {
	t.Helper()
	store := Profiles{Path: service.profilesPath}
	profiles, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	return profiles[name]
}

func saveTestProfile(t *testing.T, service *Service, name string, profile Profile) {
	t.Helper()
	store := Profiles{Path: service.profilesPath}
	profiles, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	profiles[name] = profile
	err = store.Save(profiles)
	if err != nil {
		t.Fatal(err)
	}
}

func testRevision(t *testing.T, service *Service, name string) string {
	t.Helper()
	store := Profiles{Path: service.profilesPath}
	binding, err := store.Inspect(name)
	if err != nil {
		t.Fatal(err)
	}
	return binding.Revision
}

func TestExecFreshConnectionsExitStatusAndLimits(t *testing.T) {
	server := serveSSH(t)
	service, _ := testService(t, server)
	for _, command := range []string{"ok", "fail", "flood", "flood_stderr", "wait", "interrupt", "exact_limit"} {
		t.Run(command, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			if command == "wait" {
				ctx, cancel = context.WithTimeout(ctx, 100*time.Millisecond)
				defer cancel()
			}
			out, err := service.Exec(ctx, ExecRequest{Connection: "test", ConnectionRevision: testRevision(t, service, "test"), Command: command})
			var failure *OperationError
			want := map[string]string{"fail": "ssh_exit", "flood": "ssh_output_too_large", "flood_stderr": "ssh_output_too_large"}[command]
			if errors.As(err, &failure) != (want != "") || (failure != nil && failure.Code != want) {
				t.Fatalf("operation error = %#v, want code %q", failure, want)
			}
			switch command {
			case "ok":
				if err != nil || out.ExitCode != 0 || out.Stdout != "hello [REDACTED]" {
					t.Fatal(out, err)
				}
			case "fail":
				if err == nil || out.ExitCode != 7 || out.Stderr != "problem [REDACTED]" {
					t.Fatal(out, err)
				}
			case "exact_limit":
				if err != nil || out.ExitCode != 0 || out.Stdout != strings.Repeat("x", MaxOutputBytes) {
					t.Fatal("output at the limit was rejected", err)
				}
			case "flood", "flood_stderr":
				if err == nil || out.Stdout != "" || out.Stderr != "" {
					t.Fatal("overflow exposed partial output", out, err)
				}
			case "interrupt":
				if err == nil || out.Stdout != "" || out.Stderr != "" {
					t.Fatal("interruption exposed partial output", out, err)
				}
			case "wait":
				if out.Stdout != "" || out.Stderr != "" {
					t.Fatal("cancellation exposed partial output", out, err)
				}
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Fatal(out, err)
				}
			}
		})
	}
	if server.calls.Load() != 7 {
		t.Fatal("connections were reused", server.calls.Load())
	}
}

func TestTransferPermissionsIntegrityAndNoClobber(t *testing.T) {
	server := serveSSH(t)
	service, _ := testService(t, server)
	err := service.WS.WriteFile("source.txt", []byte("payload"), 0600)
	if err != nil {
		t.Fatal(err)
	}
	var actions []string
	authorize := func(ctx context.Context, action, filename string) error {
		actions = append(actions, action+":"+filename)
		return nil
	}
	in := TransferRequest{Connection: "test", ConnectionRevision: testRevision(t, service, "test"), LocalPath: "source.txt", RemotePath: "/remote.txt"}
	_, err = service.Transfer(t.Context(), in, Upload, func(context.Context, string, string) error { return fmt.Errorf("denied") })
	if err == nil || server.calls.Load() != 0 {
		t.Fatal("denial connected", err)
	}
	uploaded, err := service.Transfer(t.Context(), in, Upload, authorize)
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.Transfer(t.Context(), in, Upload, authorize)
	if err == nil {
		t.Fatal("upload replaced existing destination")
	}
	in.LocalPath = "saved.txt"
	downloaded, err := service.Transfer(t.Context(), in, Download, authorize)
	if err != nil {
		t.Fatal(err)
	}
	if downloaded.Size != 7 || downloaded.SHA256 != uploaded.SHA256 {
		t.Fatal(uploaded, downloaded)
	}
	_, err = service.Transfer(t.Context(), in, Download, authorize)
	if err == nil {
		t.Fatal("download replaced existing destination")
	}
	content, err := service.WS.ReadFile("saved.txt")
	if err != nil || string(content) != "payload" {
		t.Fatal(string(content), err)
	}
	in.LocalPath, in.MaxBytes = "too-small.txt", 3
	_, err = service.Transfer(t.Context(), in, Download, authorize)
	if err == nil {
		t.Fatal("download exceeded max_bytes")
	}
	_, err = service.WS.Stat(in.LocalPath)
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatal("partial destination exists", err)
	}
	if actions[0] != "read_file:source.txt" || actions[2] != "write_file:saved.txt" {
		t.Fatal(actions)
	}
	files, err := service.WS.ReadDir(".")
	if err != nil || len(files) != 2 {
		t.Fatal("temporary files leaked", files, err)
	}
}

func TestHostKeyRejectionLiveProfilesAndKeyAuth(t *testing.T) {
	server := serveSSH(t)
	service, filename := testService(t, server)
	profile := testProfile(t, service, "test")
	revision := testRevision(t, service, "test")
	err := os.WriteFile(filename, []byte(`{}`), 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.Exec(t.Context(), ExecRequest{Connection: "test", ConnectionRevision: revision, Command: "ok"})
	if err == nil || server.calls.Load() != 0 {
		t.Fatal("removed binding connected", err)
	}
	saveTestProfile(t, service, "test", profile)

	block, err := gossh.MarshalPrivateKey(server.private, "test")
	if err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(t.TempDir(), "id_ed25519")
	err = os.WriteFile(keyPath, pem.EncodeToMemory(block), 0600)
	if err != nil {
		t.Fatal(err)
	}
	profile.PasswordEnv, profile.PrivateKey = "", keyPath
	_, _, err = profile.clientConfig(credentials.Store{})
	if err != nil {
		t.Fatal("private key parsing", err)
	}
	saveTestProfile(t, service, "test", profile)
	_, err = service.Exec(t.Context(), ExecRequest{Connection: "test", ConnectionRevision: testRevision(t, service, "test"), Command: "ok"})
	if err != nil {
		t.Fatal("private key authentication", err)
	}

	t.Setenv("GEKTOR_TEST_SSH_PASSPHRASE", "passphrase")
	block, err = gossh.MarshalPrivateKeyWithPassphrase(server.private, "test", []byte("passphrase"))
	if err != nil {
		t.Fatal(err)
	}
	err = os.WriteFile(keyPath, pem.EncodeToMemory(block), 0600)
	if err != nil {
		t.Fatal(err)
	}
	profile.PassphraseEnv = "GEKTOR_TEST_SSH_PASSPHRASE"
	saveTestProfile(t, service, "test", profile)
	_, err = service.Exec(t.Context(), ExecRequest{Connection: "test", ConnectionRevision: testRevision(t, service, "test"), Command: "ok"})
	if err != nil {
		t.Fatal("encrypted key authentication", err)
	}

	err = os.WriteFile(profile.KnownHosts, nil, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.Exec(t.Context(), ExecRequest{Connection: "test", ConnectionRevision: testRevision(t, service, "test"), Command: "ok"})
	if err == nil || !strings.Contains(err.Error(), "knownhosts") {
		t.Fatal("unknown host key accepted", err)
	}

	_, changed, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	changedSigner, err := gossh.NewSignerFromKey(changed)
	if err != nil {
		t.Fatal(err)
	}
	err = os.WriteFile(profile.KnownHosts, []byte(knownhosts.Line([]string{server.address}, changedSigner.PublicKey())+"\n"), 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.Exec(t.Context(), ExecRequest{Connection: "test", ConnectionRevision: testRevision(t, service, "test"), Command: "ok"})
	if err == nil || !strings.Contains(err.Error(), "key mismatch") {
		t.Fatal("changed host key accepted", err)
	}
}

func TestCancellationInterruptsHandshake(t *testing.T) {
	server := serveSSH(t)
	service, _ := testService(t, server)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		socket, acceptErr := listener.Accept()
		if acceptErr != nil {
			return
		}
		defer socket.Close()
		// A broken client must fail the assertion instead of hanging the suite.
		socket.SetDeadline(time.Now().Add(2 * time.Second))
		io.Copy(io.Discard, socket)
	}()
	t.Cleanup(func() { listener.Close(); <-done })
	address := listener.Addr().(*net.TCPAddr)
	profile := testProfile(t, service, "test")
	profile.Host, profile.Port = address.IP.String(), address.Port
	saveTestProfile(t, service, "test", profile)

	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	started := time.Now()
	_, err = service.Exec(ctx, ExecRequest{Connection: "test", ConnectionRevision: testRevision(t, service, "test"), Command: "ok"})
	if err == nil || ctx.Err() == nil || time.Since(started) > time.Second {
		t.Fatal("handshake did not honor cancellation", err)
	}
}

func TestConnectionCheckAuthenticatesWithoutOpeningChannels(t *testing.T) {
	server := serveSSH(t)
	service, _ := testService(t, server)
	err := service.Check(t.Context(), "test")
	if err != nil {
		t.Fatal(err)
	}
	if server.calls.Load() != 1 || server.channels.Load() != 0 {
		t.Fatal("connection test opened a remote operation")
	}

	t.Setenv("GEKTOR_TEST_SSH_PASSWORD", "wrong-private-value")
	err = service.Check(t.Context(), "test")
	if err == nil || strings.Contains(err.Error(), "wrong-private-value") {
		t.Fatal("authentication failure missing or leaked secret", err)
	}
	t.Setenv("GEKTOR_TEST_SSH_PASSWORD", "test-secret")
	err = os.WriteFile(testProfile(t, service, "test").KnownHosts, nil, 0600)
	if err != nil {
		t.Fatal(err)
	}
	err = service.Check(t.Context(), "test")
	if err == nil {
		t.Fatal("unknown host key accepted")
	}
	if server.channels.Load() != 0 {
		t.Fatal("failed test opened a remote operation")
	}
}

func TestConnectionCheckCancellationJoinsHandshake(t *testing.T) {
	server := serveSSH(t)
	service, _ := testService(t, server)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	host, portText, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}
	p := testProfile(t, service, "test")
	p.Host, p.Port = host, port
	saveTestProfile(t, service, "test", p)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	err = service.Check(ctx, "test")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("handshake did not preserve cancellation", err)
	}
	socket, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	socket.Close()
}

func TestRedactCredentialsInsideText(t *testing.T) {
	secret := "pass\"word"
	encoded, err := json.Marshal(secret)
	if err != nil {
		t.Fatal(err)
	}
	escaped := string(encoded[1 : len(encoded)-1])
	text := "prefix" + secret + "suffix " + escaped + " untouched"
	got := redact(text, []string{secret})
	want := "prefix[REDACTED]suffix [REDACTED] untouched"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
