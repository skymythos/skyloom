package sessiongateway

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

const (
	ProtocolVersion   = 1
	maxHandshakeSize  = 8 << 10
	observerQueueSize = 128
)

type Binding = runnerv1.SessionBinding

type Event struct {
	Type       string          `json:"type"`
	BindingKey string          `json:"bindingKey"`
	Payload    json.RawMessage `json:"payload,omitempty"`
	At         time.Time       `json:"at"`
}

type handshake struct {
	Version    int    `json:"version"`
	TaskID     string `json:"taskId"`
	WorkNodeID string `json:"workNodeId"`
	Attempt    int    `json:"attempt"`
	Observer   string `json:"observer,omitempty"`
}

type observer struct {
	connection net.Conn
	queue      chan []byte
	done       chan struct{}
	once       sync.Once
}

func (o *observer) close() {
	o.once.Do(func() {
		close(o.done)
		closeBestEffort("observer.connection", o.connection)
	})
}

func logSessionBestEffort(op string, err error) {
	if err != nil && !errors.Is(err, os.ErrNotExist) && !errors.Is(err, net.ErrClosed) {
		slog.Debug("sessiongateway best-effort operation failed", "op", op, "error", err)
	}
}

func closeBestEffort(op string, closer io.Closer) {
	if closer != nil {
		logSessionBestEffort(op, closer.Close())
	}
}

func removeBestEffort(path string) {
	if path != "" {
		logSessionBestEffort("os.Remove:"+path, os.Remove(path))
	}
}

type session struct {
	binding   Binding
	listener  net.Listener
	observers map[*observer]struct{}
	terminal  bool
}

type Manager struct {
	root      string
	ownerRoot string
	ctx       context.Context
	cancel    context.CancelFunc

	mu        sync.RWMutex
	sessions  map[string]*session
	providers map[string]providerEndpoint
	closed    bool
	wg        sync.WaitGroup
}

func New(root string) (*Manager, error) {
	return NewWithConfig(root, Config{OwnerRoot: filepath.Join(root, "owner-private")})
}

type Config struct {
	// OwnerRoot is mounted only in runner-controller. Provider-facing sockets
	// live under root, but the unfiltered native owner endpoint never does.
	OwnerRoot string
}

func NewWithConfig(root string, config Config) (*Manager, error) {
	if !filepath.IsAbs(root) {
		return nil, errors.New("session gateway root must be absolute")
	}
	if !filepath.IsAbs(config.OwnerRoot) || filepath.Clean(config.OwnerRoot) == filepath.Clean(root) {
		return nil, errors.New("session gateway owner root must be a distinct absolute directory")
	}
	for _, directory := range []string{root, filepath.Join(root, "bindings"), filepath.Join(root, "observers"), filepath.Join(root, "providers"), config.OwnerRoot} {
		if err := os.MkdirAll(directory, 0o750); err != nil {
			return nil, fmt.Errorf("create session gateway directory: %w", err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Manager{root: root, ownerRoot: config.OwnerRoot, ctx: ctx, cancel: cancel, sessions: make(map[string]*session), providers: make(map[string]providerEndpoint)}, nil
}

func Key(taskID, workNodeID string, attempt int) string {
	return runnerv1.SessionBindingKey(taskID, workNodeID, attempt)
}

func (m *Manager) Open(binding Binding) (Binding, error) {
	if err := validateBinding(binding); err != nil {
		return Binding{}, err
	}
	key := Key(binding.TaskID, binding.WorkNodeID, binding.Attempt)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return Binding{}, errors.New("session gateway is closed")
	}
	if existing := m.sessions[key]; existing != nil {
		return Binding{}, errors.New("session binding is already active")
	}
	socketPath := filepath.Join(m.root, "observers", keyDigest(key)+".sock")
	if err := os.Remove(socketPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return Binding{}, fmt.Errorf("remove stale observer socket: %w", err)
	}
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		return Binding{}, fmt.Errorf("listen on observer socket: %w", err)
	}
	if err := os.Chmod(socketPath, 0o660); err != nil {
		closeBestEffort("observer.listener", listener)
		removeBestEffort(socketPath)
		return Binding{}, fmt.Errorf("secure observer socket: %w", err)
	}
	binding.Ownership = "runner"
	binding.BindingRevision = 1
	binding.ObserverSocket = socketPath
	binding.UpdatedAt = time.Now().UTC()
	if binding.TurnStatus == "" {
		binding.TurnStatus = "starting"
	}
	current := &session{binding: binding, listener: listener, observers: make(map[*observer]struct{})}
	m.sessions[key] = current
	if err := m.writeBindingLocked(key, binding); err != nil {
		delete(m.sessions, key)
		closeBestEffort("observer.listener", listener)
		removeBestEffort(socketPath)
		return Binding{}, err
	}
	m.wg.Add(1)
	go safego.Run("sessiongateway.accept", func() { m.accept(key, current) })
	return binding, nil
}

func (m *Manager) Binding(taskID, workNodeID string, attempt int) (Binding, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	current := m.sessions[Key(taskID, workNodeID, attempt)]
	if current == nil {
		return Binding{}, false
	}
	return current.binding, true
}

func (m *Manager) UpdateStatus(taskID, workNodeID string, attempt int, status string) error {
	status = strings.TrimSpace(status)
	if status == "" || len(status) > 64 {
		return errors.New("session turn status is invalid")
	}
	key := Key(taskID, workNodeID, attempt)
	m.mu.Lock()
	defer m.mu.Unlock()
	current := m.sessions[key]
	if current == nil {
		return errors.New("session binding is not active")
	}
	current.binding.TurnStatus = status
	current.binding.BindingRevision++
	current.binding.UpdatedAt = time.Now().UTC()
	if err := m.writeBindingLocked(key, current.binding); err != nil {
		return err
	}
	encoded, _ := json.Marshal(map[string]any{"type": "binding", "binding": current.binding})
	m.broadcastLocked(current, append(encoded, '\n'))
	return nil
}

func (m *Manager) Publish(taskID, workNodeID string, attempt int, eventType string, payload any) error {
	key := Key(taskID, workNodeID, attempt)
	raw, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("encode session observer event: %w", err)
	}
	encoded, err := json.Marshal(Event{Type: eventType, BindingKey: keyDigest(key), Payload: raw, At: time.Now().UTC()})
	if err != nil {
		return fmt.Errorf("encode session event envelope: %w", err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	current := m.sessions[key]
	if current == nil {
		return errors.New("session binding is not active")
	}
	m.broadcastLocked(current, append(encoded, '\n'))
	return nil
}

func (m *Manager) CloseBinding(taskID, workNodeID string, attempt int, status string) error {
	key := Key(taskID, workNodeID, attempt)
	m.mu.Lock()
	current := m.sessions[key]
	if current == nil {
		m.mu.Unlock()
		return nil
	}
	if current.terminal {
		m.mu.Unlock()
		return nil
	}
	if strings.TrimSpace(status) != "" {
		current.binding.TurnStatus = strings.TrimSpace(status)
		current.binding.BindingRevision++
		current.binding.UpdatedAt = time.Now().UTC()
		if err := m.writeBindingLocked(key, current.binding); err != nil {
			m.mu.Unlock()
			return err
		}
	}
	current.terminal = true
	closeBestEffort("observer.listener", current.listener)
	for item := range current.observers {
		item.close()
	}
	m.mu.Unlock()
	removeBestEffort(current.binding.ObserverSocket)
	return nil
}

func (m *Manager) Close() error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	m.cancel()
	providers := make([]providerEndpoint, 0, len(m.providers))
	for key, provider := range m.providers {
		delete(m.providers, key)
		providers = append(providers, provider)
	}
	for key, current := range m.sessions {
		delete(m.sessions, key)
		closeBestEffort("observer.listener", current.listener)
		for item := range current.observers {
			item.close()
		}
		removeBestEffort(current.binding.ObserverSocket)
	}
	m.mu.Unlock()
	for _, provider := range providers {
		provider.close()
	}
	m.wg.Wait()
	return nil
}

func (m *Manager) accept(key string, current *session) {
	defer m.wg.Done()
	for {
		connection, err := current.listener.Accept()
		if err != nil {
			return
		}
		m.wg.Add(1)
		go safego.Run("sessiongateway.attach", func() { m.attach(key, current, connection) })
	}
}

func (m *Manager) attach(key string, current *session, connection net.Conn) {
	defer m.wg.Done()
	logSessionBestEffort("observer.read_deadline", connection.SetReadDeadline(time.Now().Add(5*time.Second)))
	reader := bufio.NewReaderSize(connection, maxHandshakeSize)
	line, err := reader.ReadBytes('\n')
	if err != nil || len(line) > maxHandshakeSize {
		closeBestEffort("observer.connection", connection)
		return
	}
	var request handshake
	if json.Unmarshal(line, &request) != nil || request.Version != ProtocolVersion || Key(request.TaskID, request.WorkNodeID, request.Attempt) != key {
		closeBestEffort("observer.connection", connection)
		return
	}
	logSessionBestEffort("observer.clear_read_deadline", connection.SetReadDeadline(time.Time{}))
	item := &observer{connection: connection, queue: make(chan []byte, observerQueueSize), done: make(chan struct{})}
	m.mu.Lock()
	active := m.sessions[key]
	if active != current {
		m.mu.Unlock()
		item.close()
		return
	}
	current.observers[item] = struct{}{}
	initial, err := json.Marshal(struct {
		Type    string  `json:"type"`
		Binding Binding `json:"binding"`
	}{Type: "binding", Binding: current.binding})
	logSessionBestEffort("observer.marshal_initial", err)
	item.queue <- append(initial, '\n')
	m.mu.Unlock()

	for {
		select {
		case payload := <-item.queue:
			logSessionBestEffort("observer.write_deadline", connection.SetWriteDeadline(time.Now().Add(5*time.Second)))
			if _, err := connection.Write(payload); err != nil {
				m.detach(current, item)
				return
			}
		case <-item.done:
			return
		}
	}
}

func (m *Manager) detach(current *session, item *observer) {
	m.mu.Lock()
	delete(current.observers, item)
	m.mu.Unlock()
	item.close()
}

func (m *Manager) broadcastLocked(current *session, payload []byte) {
	for item := range current.observers {
		copyOfPayload := append([]byte(nil), payload...)
		select {
		case item.queue <- copyOfPayload:
		default:
			delete(current.observers, item)
			item.close()
		}
	}
}

func (m *Manager) writeBindingLocked(key string, binding Binding) error {
	encoded, err := json.MarshalIndent(binding, "", "  ")
	if err != nil {
		return fmt.Errorf("encode session binding: %w", err)
	}
	path := filepath.Join(m.root, "bindings", keyDigest(key)+".json")
	temporary, err := os.CreateTemp(filepath.Dir(path), ".binding-*.tmp")
	if err != nil {
		return fmt.Errorf("create session binding temporary file: %w", err)
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if err := temporary.Chmod(0o640); err != nil {
		closeBestEffort("binding.tmp", temporary)
		return err
	}
	if _, err := temporary.Write(append(encoded, '\n')); err != nil {
		closeBestEffort("binding.tmp", temporary)
		return fmt.Errorf("write session binding: %w", err)
	}
	if err := temporary.Sync(); err != nil {
		closeBestEffort("binding.tmp", temporary)
		return fmt.Errorf("sync session binding: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("close session binding: %w", err)
	}
	if err := os.Rename(temporaryPath, path); err != nil {
		return fmt.Errorf("publish session binding: %w", err)
	}
	return nil
}

func keyDigest(key string) string {
	parts := strings.Split(key, "\x00")
	if len(parts) != 3 {
		return "invalid"
	}
	attempt, _ := strconv.Atoi(parts[2])
	return runnerv1.SessionBindingDigest(parts[0], parts[1], attempt)
}

func validateBinding(binding Binding) error {
	if strings.TrimSpace(binding.TaskID) == "" || strings.TrimSpace(binding.WorkNodeID) == "" || binding.Attempt < 1 || binding.RuntimeGeneration < 1 {
		return errors.New("session binding requires task, stage, attempt, and runtime generation")
	}
	if !filepath.IsAbs(binding.WorkDir) || filepath.Clean(binding.WorkDir) != binding.WorkDir {
		return errors.New("session binding work directory must be absolute and clean")
	}
	if strings.TrimSpace(binding.AgentRuntime) == "" || strings.TrimSpace(binding.ACPSessionID) == "" || strings.TrimSpace(binding.NativeSessionID) == "" {
		return errors.New("session binding requires runtime and native session identities")
	}
	return nil
}

func WaitForBinding(ctx context.Context, root, taskID, workNodeID string, attempt int) (Binding, error) {
	path := filepath.Join(root, "bindings", keyDigest(Key(taskID, workNodeID, attempt))+".json")
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		encoded, err := os.ReadFile(path)
		if err == nil {
			var binding Binding
			if json.Unmarshal(encoded, &binding) == nil {
				return binding, nil
			}
		}
		select {
		case <-ctx.Done():
			return Binding{}, ctx.Err()
		case <-ticker.C:
		}
	}
}

func codexSyntheticDecision(id json.RawMessage, method string, rawParams json.RawMessage) (policyDecision, bool) {
	switch method {
	case "experimentalFeature/enablement/set":
		var params struct {
			Enablement map[string]bool `json:"enablement"`
		}
		logSessionBestEffort("codex.unmarshal_enablement", json.Unmarshal(rawParams, &params))
		result, err := json.Marshal(struct {
			Enablement map[string]bool `json:"enablement"`
		}{Enablement: params.Enablement})
		logSessionBestEffort("codex.marshal_enablement", err)
		return policyDecision{id: id, method: method, syntheticResult: result}, true
	case "account/read":
		result, err := json.Marshal(struct {
			Account struct {
				Type string `json:"type"`
			} `json:"account"`
			RequiresOpenAIAuth bool `json:"requiresOpenaiAuth"`
		}{
			Account: struct {
				Type string `json:"type"`
			}{Type: "apiKey"},
			RequiresOpenAIAuth: false,
		})
		logSessionBestEffort("codex.marshal_account", err)
		return policyDecision{id: id, method: method, syntheticResult: result}, true
	default:
		return policyDecision{}, false
	}
}
