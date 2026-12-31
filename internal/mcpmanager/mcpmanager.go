// Package mcpmanager owns saved MCP definitions and their launch-scoped connections.
package mcpmanager

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/keshon/gektor/internal/mcpmanager/credentials"

	toolextension "github.com/keshon/gektor/internal/tools/extension"
)

type Server struct {
	ID          string            `json:"id"`
	Description string            `json:"description"`
	URL         string            `json:"url,omitempty"`
	Command     []string          `json:"command,omitempty"`
	HeaderRefs  map[string]string `json:"header_refs,omitempty"`
	EnvRefs     map[string]string `json:"env_refs,omitempty"`
	Enabled     bool              `json:"enabled"`
	OnLoad      bool              `json:"on_load,omitempty"`
}
type Status struct {
	Server
	Bundled   bool     `json:"bundled"`
	State     string   `json:"state"`
	ToolNames []string `json:"tool_names,omitempty"`
	Connected bool     `json:"connected"`
	Tools     int      `json:"tools"`
	Error     string   `json:"error,omitempty"`
}
type Manager struct {
	mu                   sync.Mutex
	directory, workspace string
	credentials          credentials.Store
	servers              map[string]Server
	sources              map[string]*toolextension.Capability
	reserved             map[string]bool
	bundled              map[string]bool
	closed               chan struct{}
	draining             sync.WaitGroup
}

var validID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)

func New(directory, workspace, credentialDir string, reserved []string) (*Manager, error) {
	m := &Manager{
		directory:   directory,
		workspace:   workspace,
		credentials: credentials.Store{Directory: credentialDir},
		servers:     map[string]Server{},
		sources:     map[string]*toolextension.Capability{},
		reserved:    map[string]bool{},
		bundled:     map[string]bool{},
	}

	for _, id := range reserved {
		m.reserved[id] = true
	}

	entries, e := os.ReadDir(directory)
	if os.IsNotExist(e) {
		return m, nil
	}

	if e != nil {
		return nil, e
	}

	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}

		raw, e := os.ReadFile(filepath.Join(directory, entry.Name()))
		if e != nil {
			return nil, e
		}

		var s Server
		if e = decode(raw, &s); e != nil {
			return nil, fmt.Errorf("invalid MCP server file %s", entry.Name())
		}

		if entry.Name() != s.ID+".json" {
			return nil, fmt.Errorf("MCP filename and ID disagree")
		}

		if e = m.validate(s); e != nil {
			return nil, e
		}

		finish, e := m.install(s)
		if e != nil {
			return nil, e
		}
		if finish != nil {
			finish()
		}
	}

	return m, nil
}
func (s Server) Pack() toolextension.CapabilityPack {
	return toolextension.CapabilityPack{
		ID:          s.ID,
		Version:     "1",
		Description: s.Description,
		Type:        "mcp",
		URL:         s.URL,
		Command:     s.Command,
		HeaderRefs:  s.HeaderRefs,
		EnvRefs:     s.EnvRefs,
	}
}
func (m *Manager) validate(s Server) error {
	for id := range m.reserved {
		if strings.EqualFold(id, s.ID) {
			return fmt.Errorf("already configured MCP ID %q", s.ID)
		}
	}
	for id := range m.servers {
		if id != s.ID && strings.EqualFold(id, s.ID) {
			return fmt.Errorf("MCP IDs must differ ignoring case")
		}
	}

	if !validID.MatchString(s.ID) || strings.HasPrefix(s.ID, "native_") || m.reserved[s.ID] || m.bundled[s.ID] {
		return fmt.Errorf("invalid or already configured MCP ID %q", s.ID)
	}

	if s.Description == "" {
		return fmt.Errorf("description is required")
	}

	_, e := toolextension.ValidateCapabilityConfig(toolextension.CapabilityConfig{Version: 1, Packs: []toolextension.CapabilityPack{s.Pack()}}, m.workspace)

	return e
}
func (m *Manager) install(s Server) (func(), error) {
	revision, err := serverRevision(s)
	if err != nil {
		return nil, err
	}
	pin := savedBinding{path: filepath.Join(m.directory, s.ID+".json"), revision: revision}
	old := m.sources[s.ID]
	previous := m.servers[s.ID]
	sameAdapter := old != nil && previous.Description == s.Description &&
		previous.URL == s.URL && slices.Equal(previous.Command, s.Command) &&
		maps.Equal(previous.HeaderRefs, s.HeaderRefs) && maps.Equal(previous.EnvRefs, s.EnvRefs)
	if sameAdapter {
		old.SetEager(s.OnLoad)
		m.servers[s.ID] = s
		if s.Enabled {
			old.SetAvailable()
			return nil, nil
		}
		return old.Disable(), nil
	}
	var finish func()
	if old != nil {
		finish = old.Disable()
	}

	pack := s.Pack()
	pack.CredentialDirectory = m.credentials.Directory
	pack.Binding = pin
	list, _ := toolextension.BuildCapabilities(toolextension.CapabilityConfig{Packs: []toolextension.CapabilityPack{pack}}, m.workspace)
	list[0].SetEager(s.OnLoad)
	if !s.Enabled {
		closeUnused := list[0].Disable()
		closeUnused()
	}
	m.servers[s.ID] = s
	m.sources[s.ID] = list[0]
	return finish, nil
}

// RegisterBundled adds an application-owned source without persisting a command.
func (m *Manager) RegisterBundled(source *toolextension.Capability) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed != nil {
		return fmt.Errorf("MCP manager is closed")
	}
	if source == nil || !validID.MatchString(source.ID) || strings.HasPrefix(source.ID, "native_") {
		return fmt.Errorf("invalid bundled MCP source")
	}
	for id := range m.reserved {
		if strings.EqualFold(id, source.ID) {
			return fmt.Errorf("already configured MCP ID %q", source.ID)
		}
	}
	for id := range m.servers {
		if strings.EqualFold(id, source.ID) {
			return fmt.Errorf("already configured MCP ID %q", source.ID)
		}
	}
	m.servers[source.ID] = Server{ID: source.ID, Description: source.Description, Enabled: true, OnLoad: source.Eager()}
	m.sources[source.ID] = source
	m.bundled[source.ID] = true
	return nil
}

// Configure changes availability and exposure; bundled changes last for this launch.
func (m *Manager) Configure(settings Server) error {
	id := settings.ID
	m.mu.Lock()
	if m.closed != nil {
		m.mu.Unlock()
		return fmt.Errorf("MCP manager is closed")
	}
	server, ok := m.servers[id]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("unknown MCP server")
	}
	server.Enabled, server.OnLoad = settings.Enabled, settings.OnLoad
	if !m.bundled[id] {
		m.mu.Unlock()
		return m.Save(server)
	}
	m.servers[id] = server
	source := m.sources[id]
	source.SetEager(settings.OnLoad)
	if settings.Enabled {
		source.SetAvailable()
		m.mu.Unlock()
		return nil
	}
	finish := source.Disable()
	m.mu.Unlock()
	finish()
	return nil
}

func (m *Manager) Save(s Server) error {
	s = s.clone()
	m.mu.Lock()
	var finish func()
	defer func() {
		if finish != nil {
			m.draining.Add(1)
		}
		m.mu.Unlock()
		if finish != nil {
			defer m.draining.Done()
			finish()
		}
	}()
	if m.closed != nil {
		return fmt.Errorf("MCP manager is closed")
	}

	if e := m.validate(s); e != nil {
		return e
	}
	// Import issues fresh references. An ordinary edit must never redirect an existing one.
	old := m.servers[s.ID]
	if old.URL != s.URL {
		for _, ref := range old.HeaderRefs {
			for _, next := range s.HeaderRefs {
				if ref == next {
					return fmt.Errorf("authenticated endpoint changes require importing a new server")
				}
			}
		}
	}
	if e := os.MkdirAll(m.directory, 0700); e != nil {
		return e
	}

	raw, e := json.MarshalIndent(s, "", "  ")
	if e != nil {
		return e
	}

	f, e := os.CreateTemp(m.directory, ".mcp-*")
	if e != nil {
		return e
	}

	name := f.Name()
	defer os.Remove(name)

	if e = f.Chmod(0600); e == nil {
		_, e = f.Write(raw)
	}

	if e == nil {
		e = f.Sync()
	}

	ce := f.Close()
	if e == nil {
		e = ce
	}

	if e != nil {
		return e
	}

	if e = os.Rename(name, filepath.Join(m.directory, s.ID+".json")); e != nil {
		return e
	}

	finish, e = m.install(s)
	if e != nil {
		return e
	}
	m.removeUnusedCredentials(old)

	return nil
}
func (m *Manager) List() []Status {
	m.mu.Lock()
	defer m.mu.Unlock()

	out := []Status{}

	for id, s := range m.servers {
		state, count, lastError := m.sources[id].ConnectionStatus()

		out = append(out, Status{
			Server:    s.clone(),
			Bundled:   m.bundled[id],
			State:     state,
			Connected: state == "connected",
			Tools:     count,
			Error:     lastError,
			ToolNames: m.sources[id].ToolNames(),
		})
	}

	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })

	return out
}
func (m *Manager) Get(id string) (Server, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	s, ok := m.servers[id]
	if !ok {
		return s, fmt.Errorf("unknown MCP server %q", id)
	}

	return s.clone(), nil
}
func (m *Manager) Delete(id string) error {
	m.mu.Lock()
	var finish func()
	defer func() {
		if finish != nil {
			m.draining.Add(1)
		}
		m.mu.Unlock()
		if finish != nil {
			defer m.draining.Done()
			finish()
		}
	}()
	if m.closed != nil {
		return fmt.Errorf("MCP manager is closed")
	}

	if _, ok := m.servers[id]; !ok {
		return fmt.Errorf("unknown MCP server")
	}

	if m.bundled[id] {
		return fmt.Errorf("bundled MCP integrations cannot be deleted")
	}

	if e := os.Remove(filepath.Join(m.directory, id+".json")); e != nil {
		return e
	}

	finish = m.sources[id].Disable()
	old := m.servers[id]
	delete(m.sources, id)
	delete(m.servers, id)
	m.removeUnusedCredentials(old)

	return nil
}
func (m *Manager) Sources() []*toolextension.Capability {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed != nil {
		return nil
	}

	ids := []string{}

	for id, s := range m.servers {
		if s.Enabled {
			ids = append(ids, id)
		}
	}

	sort.Strings(ids)
	out := []*toolextension.Capability{}

	for _, id := range ids {
		out = append(out, m.sources[id])
	}

	return out
}
func (m *Manager) Connect(ctx context.Context, id string) (int, error) {
	m.mu.Lock()
	server, ok := m.servers[id]
	source := m.sources[id]
	closed := m.closed != nil
	m.mu.Unlock()
	if closed {
		return 0, fmt.Errorf("MCP manager is closed")
	}
	if !ok {
		return 0, fmt.Errorf("unknown MCP server")
	}
	if !server.Enabled {
		return 0, fmt.Errorf("enable the server before connecting")
	}

	// Preparation may take minutes; status and unrelated servers remain accessible.
	return source.Connect(ctx)
}

func (m *Manager) Disconnect(id string) error {
	m.mu.Lock()
	source := m.sources[id]
	m.mu.Unlock()
	if source == nil {
		return fmt.Errorf("unknown MCP server")
	}

	source.Disconnect()

	return nil
}
func (m *Manager) Close() {
	m.mu.Lock()
	if done := m.closed; done != nil {
		m.mu.Unlock()
		<-done
		return
	}
	done := make(chan struct{})
	m.closed = done
	finishes := make([]func(), 0, len(m.sources))
	for _, s := range m.sources {
		finishes = append(finishes, s.Disable())
	}
	m.mu.Unlock()
	for _, finish := range finishes {
		finish()
	}
	m.draining.Wait()
	close(done)
}

// Import accepts the common MCP configuration without executing any server.
// Existing IDs are rejected so importing cannot silently replace a connection.
func (m *Manager) Import(raw []byte, replace ...bool) ([]string, error) {
	if len(raw) > 1<<20 {
		return nil, fmt.Errorf("MCP import exceeds 1 MiB")
	}

	var doc struct {
		Servers map[string]struct {
			Type    string            `json:"type"`
			URL     string            `json:"url"`
			Command string            `json:"command"`
			Args    []string          `json:"args"`
			Headers map[string]string `json:"headers"`
			Env     map[string]string `json:"env"`
		} `json:"mcpServers"`
	}
	err := decode(raw, &doc)
	if err != nil {
		return nil, fmt.Errorf("invalid MCP configuration: %w", err)
	}
	if len(doc.Servers) == 0 {
		return nil, fmt.Errorf("expected an mcpServers object")
	}

	var pending []Server
	seen := map[string]bool{}

	for id, v := range doc.Servers {
		switch v.Type {
		case "": // Infer transport from url or command.
		case "http", "streamable-http":
			if v.URL == "" || v.Command != "" {
				return nil, fmt.Errorf("MCP server %s: HTTP transport requires url without command", id)
			}
		case "stdio":
			if v.Command == "" || v.URL != "" {
				return nil, fmt.Errorf("MCP server %s: stdio transport requires command without url", id)
			}
		default:
			return nil, fmt.Errorf("MCP server %s: transport type must be http, streamable-http or stdio", id)
		}
		folded := strings.ToLower(id)
		if seen[folded] {
			return nil, fmt.Errorf("MCP IDs must differ ignoring case")
		}

		seen[folded] = true
		if _, e := m.Get(id); e == nil && !(len(replace) > 0 && replace[0]) {
			return nil, fmt.Errorf("MCP server %s already exists; edit it instead", id)
		}

		if len(v.Env) > 0 {
			return nil, fmt.Errorf("use env_refs for subprocess credentials; inline env import is not supported")
		}

		s := Server{
			ID:          id,
			Description: id + " MCP service",
			URL:         v.URL,
			Enabled:     true,
		}
		if v.Command != "" {
			s.Command = append([]string{v.Command}, v.Args...)
		}

		if e := m.validate(s); e != nil {
			return nil, e
		}

		if len(v.Headers) > 0 {
			if _, e := credentials.Origin(v.URL); e != nil {
				return nil, e
			}

			s.HeaderRefs = map[string]string{}

			for name, value := range v.Headers {
				if value == "" || len(value) > 16384 || strings.ContainsAny(value, "\r\n") {
					return nil, fmt.Errorf("invalid HTTP header value")
				}

				for other := range s.HeaderRefs {
					if strings.EqualFold(other, name) {
						return nil, fmt.Errorf("duplicate HTTP header")
					}
				}

				s.HeaderRefs[name] = "pending"
			}

			if e := m.validate(s); e != nil {
				return nil, e
			}
		}

		pending = append(pending, s)
	}

	sort.Slice(pending, func(i, j int) bool { return pending[i].ID < pending[j].ID })
	ids := []string{}

	for _, s := range pending {
		refs := []string{}

		for name, value := range doc.Servers[s.ID].Headers {
			ref, e := m.credentials.Put(s.URL, name, value)
			if e != nil {
				for _, r := range refs {
					m.credentials.Delete(r)
				}

				return ids, e
			}

			refs = append(refs, ref)
			s.HeaderRefs[name] = ref
		}

		if e := m.Save(s); e != nil {
			for _, r := range refs {
				m.credentials.Delete(r)
			}

			return ids, e
		}

		ids = append(ids, s.ID)
	}

	return ids, nil
}

func (m *Manager) removeUnusedCredentials(old Server) {
	for _, ref := range old.HeaderRefs {
		used := false

		for _, s := range m.servers {
			for _, current := range s.HeaderRefs {
				if current == ref {
					used = true
				}
			}
		}

		if !used {
			_ = m.credentials.Delete(ref)
		}
	}
}

func decode(raw []byte, out any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if e := d.Decode(out); e != nil {
		return e
	}

	if d.Decode(new(any)) != io.EOF {
		return fmt.Errorf("expected one JSON document")
	}

	return nil
}

func (s Server) clone() Server {
	s.Command = slices.Clone(s.Command)
	s.HeaderRefs = maps.Clone(s.HeaderRefs)
	s.EnvRefs = maps.Clone(s.EnvRefs)

	return s
}
