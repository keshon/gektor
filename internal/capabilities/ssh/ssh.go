// Package ssh owns one authenticated connection per command or file transfer.
// Bindings and secrets resolve per call; no sessions survive a call.
package ssh

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/keshon/gektor/internal/credentials"
	"github.com/keshon/gektor/internal/workspace"
	gossh "golang.org/x/crypto/ssh"
)

const MaxFileBytes int64 = 16 << 20
const MaxOutputBytes = 64 << 10

// OperationError marks a failure that can be reported to a workflow handler.
// Trust, authorization, cancellation and lost command status stay unclassified.
type OperationError struct {
	Code string
	Err  error
}

func (e *OperationError) Error() string { return e.Err.Error() }
func (e *OperationError) Unwrap() error { return e.Err }

type Config struct {
	Workspace    *workspace.Workspace
	ProfilesPath string
	Credentials  credentials.Store
}

// Service borrows the workspace; each call reads its binding and resolves current secrets.
type Service struct {
	WS           *workspace.Workspace
	credentials  credentials.Store
	profilesPath string
}

func New(cfg Config) *Service {
	return &Service{WS: cfg.Workspace, credentials: cfg.Credentials, profilesPath: cfg.ProfilesPath}
}

type ExecRequest struct {
	Connection         string `json:"connection"`
	ConnectionRevision string `json:"connection_revision"`
	Command            string `json:"command"`
	TimeoutSeconds     int    `json:"timeout_seconds,omitempty"`
}

type ExecResult struct {
	Connection string `json:"connection"`
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	ExitCode   int    `json:"exit_code"`
}

// Connection identifies a configured endpoint without exposing credential references.
type Connection struct {
	Name     string `json:"name"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	User     string `json:"user"`
	Revision string `json:"revision"`
	Revoked  bool   `json:"revoked"`
}

// Connections reads current metadata without resolving secrets or making network calls.
func (s *Service) Connections() ([]Connection, error) {
	profiles, err := loadProfiles(s.profilesPath)
	if err != nil {
		return nil, err
	}

	connections := make([]Connection, 0, len(profiles))
	for name, profile := range profiles {
		metadata, inspectErr := connectionMetadata(s.profilesPath, name, profile)
		if inspectErr != nil {
			return nil, inspectErr
		}
		connections = append(connections, metadata)
	}
	sort.Slice(connections, func(i, j int) bool { return connections[i].Name < connections[j].Name })
	return connections, nil
}

func (s *Service) profile(name string) (Profile, error) {
	if s == nil {
		return Profile{}, fmt.Errorf("SSH unavailable")
	}
	profiles, err := loadProfiles(s.profilesPath)
	if err != nil {
		return Profile{}, err
	}
	profile, ok := profiles[name]
	if !ok {
		return Profile{}, fmt.Errorf("SSH connection %q is not registered; use ssh_connections to list names", name)
	}
	revocations := credentials.Revocations{Directory: s.profilesPath + ".revoked"}
	revoked, err := revocations.Revoked(name)
	if err != nil {
		return Profile{}, err
	}
	if revoked {
		return Profile{}, fmt.Errorf("SSH connection is revoked")
	}
	return profile, nil
}

func timeout(seconds int) (int, error) {
	if seconds == 0 {
		seconds = 30
	}
	if seconds < 1 || seconds > 600 {
		return 0, fmt.Errorf("timeout_seconds must be 1–600")
	}
	return seconds, nil
}

func ValidateExec(in ExecRequest) (ExecRequest, error) {
	if strings.TrimSpace(in.Command) == "" || len(in.Command) > 32<<10 || strings.ContainsRune(in.Command, 0) {
		return in, fmt.Errorf("command must contain 1–32768 bytes without NUL")
	}
	var err error
	in.TimeoutSeconds, err = timeout(in.TimeoutSeconds)
	return in, err
}

func (s *Service) ValidateBinding(name, revision string) error {
	_, err := s.binding(name, revision)
	return err
}

func (s *Service) Resource(connection, revision, remotePath string) (string, error) {
	profile, err := s.binding(connection, revision)
	if err != nil {
		return "", err
	}
	resource := url.URL{Scheme: "ssh", Host: profile.address(), User: url.User(profile.User), Path: remotePath, Fragment: revision}
	return resource.String(), nil
}

func dialFailure(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var network net.Error
	if errors.Is(err, fs.ErrPermission) || (errors.As(err, &network) && network.Timeout()) {
		return err
	}
	// Winsock uses separate error numbers for access denial and timeout.
	if runtime.GOOS == "windows" {
		const (
			wsaAccess   = syscall.Errno(10013)
			wsaTimedOut = syscall.Errno(10060)
		)
		if errors.Is(err, wsaAccess) || errors.Is(err, wsaTimedOut) {
			return err
		}
	}
	return &OperationError{Code: "ssh_connect_failed", Err: err}
}

// connect owns the socket and cancellation watcher. The caller must call close.
func connect(ctx context.Context, profile Profile, store credentials.Store) (*gossh.Client, func(), []string, error) {
	config, secrets, err := profile.clientConfig(store)
	if err != nil {
		return nil, nil, nil, err
	}
	dialer := net.Dialer{}
	socket, err := dialer.DialContext(ctx, "tcp", profile.address())
	if err != nil {
		return nil, nil, nil, dialFailure(ctx, err)
	}
	done, joined := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(joined)
		select {
		case <-ctx.Done():
			_ = socket.Close() // Cancellation interrupts handshake and active channels.
		case <-done:
		}
	}()
	closeSocket := func() {
		_ = socket.Close() // Socket shutdown is idempotent; operation errors take precedence.
		close(done)
		<-joined
	}

	connection, channels, requests, err := gossh.NewClientConn(socket, profile.address(), config)
	if err != nil {
		closeSocket()
		return nil, nil, nil, fmt.Errorf("SSH handshake: %s", redact(err.Error(), secrets))
	}
	client := gossh.NewClient(connection, channels, requests)
	cleanup := func() {
		_ = client.Close() // The completed operation determines success.
		closeSocket()
		_ = client.Wait() // Join the SSH transport before releasing the call.
	}
	return client, cleanup, secrets, nil
}

func (s *Service) Exec(ctx context.Context, in ExecRequest) (ExecResult, error) {
	result := ExecResult{Connection: in.Connection, ExitCode: -1}
	in, err := ValidateExec(in)
	if err != nil {
		return result, err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(in.TimeoutSeconds)*time.Second)
	defer cancel()
	profile, err := s.binding(in.Connection, in.ConnectionRevision)
	if err != nil {
		return result, err
	}
	client, closeConnection, secrets, err := connect(ctx, profile, s.credentials)
	if err != nil {
		return result, err
	}
	defer closeConnection()
	session, err := client.NewSession()
	if err != nil {
		return result, fmt.Errorf("open SSH session: %s", redact(err.Error(), secrets))
	}
	defer session.Close() // Closing a channel cannot undo a remote command.

	stdout := boundedOutput{client: client}
	stderr := boundedOutput{client: client}
	session.Stdout, session.Stderr = &stdout, &stderr
	err = session.Run(in.Command)
	result.Stdout = redact(stdout.buffer.String(), secrets)
	result.Stderr = redact(stderr.buffer.String(), secrets)
	var exit *gossh.ExitError
	switch {
	case ctx.Err() != nil:
		// Interrupted streams can end inside a credential, just like bounded output.
		result.Stdout, result.Stderr = "", ""
		return result, fmt.Errorf("SSH interrupted; remote command may still be running: %w", ctx.Err())
	case stdout.exceeded || stderr.exceeded:
		// Truncation can split a secret before redaction can recognize it.
		result.Stdout, result.Stderr = "", ""
		return result, &OperationError{Code: "ssh_output_too_large", Err: fmt.Errorf("SSH output exceeds 64 KiB per stream; output discarded; remote outcome may be incomplete")}
	case errors.As(err, &exit):
		result.ExitCode = exit.ExitStatus()
		return result, &OperationError{Code: "ssh_exit", Err: fmt.Errorf("SSH command exited with status %d", result.ExitCode)}
	case err != nil:
		result.Stdout, result.Stderr = "", ""
		return result, fmt.Errorf("SSH command interrupted; remote outcome unknown")
	}
	result.ExitCode = 0
	return result, nil
}

type boundedOutput struct {
	buffer   bytes.Buffer
	client   *gossh.Client
	exceeded bool
}

func (b *boundedOutput) Write(p []byte) (int, error) {
	remaining := MaxOutputBytes - b.buffer.Len()
	if len(p) > remaining {
		_, _ = b.buffer.Write(p[:remaining]) // bytes.Buffer cannot fail.
		b.exceeded = true
		_ = b.client.Close() // Stop remote output instead of leaving a blocked copier.
		return remaining, fmt.Errorf("SSH output limit")
	}
	return b.buffer.Write(p)
}

// Credentials can appear inside URLs or other tokens; word boundaries would leak them.
func redact(text string, secrets []string) string {
	for _, secret := range secrets {
		encoded, _ := json.Marshal(secret) // Encoding a string cannot fail.
		text = strings.ReplaceAll(text, string(encoded[1:len(encoded)-1]), "[REDACTED]")
		text = strings.ReplaceAll(text, secret, "[REDACTED]")
	}
	return text
}

// Check authenticates and verifies the configured host key, then joins the connection.
// It opens no session or SFTP channel and does not execute a remote command.
func (s *Service) Check(ctx context.Context, name string) error {
	profile, err := s.profile(name)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	_, closeConnection, _, err := connect(ctx, profile, s.credentials)
	if ctx.Err() != nil {
		if closeConnection != nil {
			closeConnection()
		}
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	closeConnection()
	return nil
}
