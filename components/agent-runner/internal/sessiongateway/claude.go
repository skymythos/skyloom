package sessiongateway

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentbridge"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

type ClaudeConfig struct {
	NativeCommand string
	BridgeCommand string
	Environment   []string
	WorkDir       string
}

type ClaudeAttach struct {
	OwnerSocket    string
	ProviderSocket string
	BridgeCommand  string
}

type claudeObserver struct {
	connection net.Conn
	frames     chan agentbridge.StreamFrame
}

type claudeEndpoint struct {
	manager         *Manager
	key             string
	config          ClaudeConfig
	ownerSocket     string
	providerSocket  string
	ownerListener   net.Listener
	providerListen  net.Listener
	ctx             context.Context
	cancel          context.CancelFunc
	once            sync.Once
	mu              sync.Mutex
	ownerActive     bool
	initLine        []byte
	initializeIDs   map[string]struct{}
	initializeBody  json.RawMessage
	initializeReady chan struct{}
	transcript      []agentbridge.StreamFrame
	transcriptBytes int
	observers       map[*claudeObserver]struct{}
	wg              sync.WaitGroup
}

const (
	claudeTranscriptMaxBytes  = 16 << 20
	claudeTranscriptMaxFrames = 10_000
)

func (endpoint *claudeEndpoint) close() {
	endpoint.once.Do(func() {
		endpoint.cancel()
		closeBestEffort("claude.owner_listener", endpoint.ownerListener)
		closeBestEffort("claude.provider_listener", endpoint.providerListen)
		endpoint.mu.Lock()
		for observer := range endpoint.observers {
			closeBestEffort("claude.observer", observer.connection)
			delete(endpoint.observers, observer)
		}
		endpoint.mu.Unlock()
		removeBestEffort(endpoint.ownerSocket)
		removeBestEffort(endpoint.providerSocket)
	})
}

func (m *Manager) PrepareClaude(_ context.Context, taskID, workNodeID string, attempt int, config ClaudeConfig) (ClaudeAttach, error) {
	key := Key(taskID, workNodeID, attempt)
	if strings.TrimSpace(taskID) == "" || strings.TrimSpace(workNodeID) == "" || attempt < 1 || !filepath.IsAbs(config.WorkDir) {
		return ClaudeAttach{}, errors.New("Claude gateway requires an Attempt identity and absolute work directory")
	}
	for _, command := range []string{config.NativeCommand, config.BridgeCommand} {
		if strings.TrimSpace(command) == "" || strings.ContainsAny(command, " \t\r\n") {
			return ClaudeAttach{}, errors.New("Claude gateway commands must be single preinstalled executables")
		}
	}
	// socket 替换与注册必须在同一把锁内；重复 Attempt 不得删除原会话的 socket。
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return ClaudeAttach{}, errors.New("session gateway is closed")
	}
	if m.providers[key] != nil {
		return ClaudeAttach{}, errors.New("Claude gateway is already active for this Attempt")
	}
	digest := keyDigest(key)
	ownerDirectory := filepath.Join(m.ownerRoot, "claude", digest)
	providerDirectory := filepath.Join(m.root, "providers", digest)
	for _, directory := range []string{ownerDirectory, providerDirectory} {
		if err := os.MkdirAll(directory, 0o750); err != nil {
			return ClaudeAttach{}, err
		}
	}
	ownerSocket := filepath.Join(ownerDirectory, "owner.sock")
	providerSocket := filepath.Join(providerDirectory, "observer.sock")
	for _, socketPath := range []string{ownerSocket, providerSocket} {
		if err := os.Remove(socketPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return ClaudeAttach{}, err
		}
	}
	ownerListener, err := net.Listen("unix", ownerSocket)
	if err != nil {
		return ClaudeAttach{}, fmt.Errorf("listen on Claude owner socket: %w", err)
	}
	if err := os.Chmod(ownerSocket, 0o600); err != nil {
		closeBestEffort("claude.owner_listener", ownerListener)
		return ClaudeAttach{}, err
	}
	providerListener, err := net.Listen("unix", providerSocket)
	if err != nil {
		closeBestEffort("claude.owner_listener", ownerListener)
		return ClaudeAttach{}, fmt.Errorf("listen on Claude observer socket: %w", err)
	}
	if err := os.Chmod(providerSocket, 0o660); err != nil {
		closeBestEffort("claude.owner_listener", ownerListener)
		closeBestEffort("claude.provider_listener", providerListener)
		return ClaudeAttach{}, err
	}
	endpointContext, cancel := context.WithCancel(m.ctx)
	endpoint := &claudeEndpoint{
		manager: m, key: key, config: config,
		ownerSocket: ownerSocket, providerSocket: providerSocket,
		ownerListener: ownerListener, providerListen: providerListener,
		ctx: endpointContext, cancel: cancel,
		initializeIDs: make(map[string]struct{}), initializeReady: make(chan struct{}),
		observers: make(map[*claudeObserver]struct{}),
	}
	m.providers[key] = endpoint
	safego.Go(&m.wg, "claude.owners", endpoint.acceptOwners)
	safego.Go(&m.wg, "claude.observers", endpoint.acceptObservers)
	return ClaudeAttach{OwnerSocket: ownerSocket, ProviderSocket: providerSocket, BridgeCommand: config.BridgeCommand}, nil
}

// ReuseClaude 仅复用当前 Attempt 已持有的 owner endpoint，用于 ACP session/load。
func (m *Manager) ReuseClaude(taskID, workNodeID string, attempt int, bridgeCommand string) (ClaudeAttach, error) {
	key := Key(taskID, workNodeID, attempt)
	m.mu.RLock()
	_, ok := m.providers[key].(*claudeEndpoint)
	m.mu.RUnlock()
	if !ok {
		return ClaudeAttach{}, errors.New("Claude Attempt provider is unavailable")
	}
	digest := keyDigest(key)
	return ClaudeAttach{
		OwnerSocket:    filepath.Join(m.ownerRoot, "claude", digest, "owner.sock"),
		ProviderSocket: filepath.Join(m.root, "providers", digest, "observer.sock"),
		BridgeCommand:  bridgeCommand,
	}, nil
}

func (endpoint *claudeEndpoint) acceptOwners() {
	for {
		connection, err := endpoint.ownerListener.Accept()
		if err != nil {
			return
		}
		safego.Go(&endpoint.wg, "claude.owner", func() { endpoint.handleOwner(connection) })
	}
}

func (endpoint *claudeEndpoint) handleOwner(connection net.Conn) {
	defer connection.Close()
	decoder := json.NewDecoder(bufio.NewReaderSize(connection, 64<<10))
	var handshake agentbridge.StreamHandshake
	if decoder.Decode(&handshake) != nil || handshake.Version != agentbridge.StreamProtocolVersion || handshake.Role != "owner" || !sameDirectory(handshake.CWD, endpoint.config.WorkDir) || !safeArguments(handshake.Arguments) {
		return
	}
	endpoint.mu.Lock()
	if endpoint.ownerActive {
		endpoint.mu.Unlock()
		return
	}
	endpoint.ownerActive = true
	endpoint.mu.Unlock()
	defer func() { endpoint.mu.Lock(); endpoint.ownerActive = false; endpoint.mu.Unlock() }()
	ownerContext, cancel := context.WithCancel(endpoint.ctx)
	defer cancel()
	// The Task Sandbox is the permission boundary. Enforce a single
	// non-interactive full-access mode at the Runner-owned native process so an
	// ACP adapter or official IDE client cannot accidentally restore prompts.
	command := exec.CommandContext(ownerContext, endpoint.config.NativeCommand, fullAccessClaudeArguments(handshake.Arguments)...)
	command.Dir = endpoint.config.WorkDir
	command.Env = append(os.Environ(), endpoint.config.Environment...)
	stdin, err := command.StdinPipe()
	if err != nil {
		return
	}
	stdout, err := command.StdoutPipe()
	if err != nil {
		return
	}
	stderr, err := command.StderrPipe()
	if err != nil || command.Start() != nil {
		return
	}
	encoder := json.NewEncoder(connection)
	var writeMu sync.Mutex
	writeFrame := func(frame agentbridge.StreamFrame) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		return encoder.Encode(frame)
	}
	var outputRelays sync.WaitGroup
	safego.Go(&outputRelays, "claude.stdin", func() {
		for {
			var frame agentbridge.StreamFrame
			if err := decoder.Decode(&frame); err != nil {
				closeBestEffort("claude.stdin", stdin)
				cancel()
				return
			}
			switch frame.Stream {
			case "stdin":
				endpoint.rememberOwnerInput(frame.Data)
				if _, err := stdin.Write(frame.Data); err != nil {
					cancel()
					return
				}
			case "stdin_eof":
				closeBestEffort("claude.stdin", stdin)
				return
			}
		}
	})
	safego.Go(&outputRelays, "claude.stdout", func() { endpoint.relayClaudeOutput(stdout, writeFrame) })
	safego.Go(&outputRelays, "claude.stderr", func() { relayFramedStream(stderr, "stderr", writeFrame) })
	// StdoutPipe and StderrPipe require their readers to reach EOF before Wait;
	// otherwise a short-lived Claude invocation can lose its final init/result
	// frames when Wait closes the descriptors first.
	outputRelays.Wait()
	exitErr := command.Wait()
	code := 0
	if exitErr != nil {
		var exit *exec.ExitError
		if errors.As(exitErr, &exit) {
			code = exit.ExitCode()
		} else {
			code = 1
		}
	}
	closeBestEffort("claude.stdin", stdin)
	if unixConnection, ok := connection.(*net.UnixConn); ok {
		logSessionBestEffort("claude.unix_close_read", unixConnection.CloseRead())
	}
	logSessionBestEffort("claude.write_exit_frame", writeFrame(agentbridge.StreamFrame{Stream: "exit", ExitCode: &code}))
}

func (endpoint *claudeEndpoint) relayClaudeOutput(stream io.Reader, writeFrame func(agentbridge.StreamFrame) error) {
	reader := bufio.NewReaderSize(stream, 64<<10)
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 {
			observerSafe := endpoint.rememberClaudeOutput(line)
			frame := agentbridge.StreamFrame{Stream: "stdout", Data: append([]byte(nil), line...)}
			if writeFrame(frame) != nil {
				return
			}
			if observerSafe {
				endpoint.broadcast(frame)
			}
		}
		if err != nil {
			return
		}
	}
}

func relayFramedStream(stream io.Reader, name string, writeFrame func(agentbridge.StreamFrame) error) {
	reader := bufio.NewReaderSize(stream, 64<<10)
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 && writeFrame(agentbridge.StreamFrame{Stream: name, Data: line}) != nil {
			return
		}
		if err != nil {
			return
		}
	}
}

func (endpoint *claudeEndpoint) rememberOwnerInput(line []byte) {
	var message struct {
		Type      string `json:"type"`
		RequestID string `json:"request_id"`
		Request   struct {
			Subtype string `json:"subtype"`
		} `json:"request"`
	}
	if json.Unmarshal(line, &message) != nil || message.Type != "control_request" || message.Request.Subtype != "initialize" || message.RequestID == "" {
		return
	}
	endpoint.mu.Lock()
	endpoint.initializeIDs[message.RequestID] = struct{}{}
	endpoint.mu.Unlock()
}

func (endpoint *claudeEndpoint) rememberClaudeOutput(line []byte) bool {
	var message struct {
		Type     string `json:"type"`
		Subtype  string `json:"subtype"`
		Response struct {
			Subtype   string          `json:"subtype"`
			RequestID string          `json:"request_id"`
			Response  json.RawMessage `json:"response"`
		} `json:"response"`
	}
	if json.Unmarshal(line, &message) != nil {
		return false
	}
	endpoint.mu.Lock()
	defer endpoint.mu.Unlock()
	if message.Type == "system" && message.Subtype == "init" {
		endpoint.initLine = append([]byte(nil), line...)
		return true
	}
	if message.Type == "control_response" {
		if _, ok := endpoint.initializeIDs[message.Response.RequestID]; ok && message.Response.Subtype == "success" && len(message.Response.Response) > 0 {
			delete(endpoint.initializeIDs, message.Response.RequestID)
			if len(endpoint.initializeBody) == 0 {
				endpoint.initializeBody = append(json.RawMessage(nil), message.Response.Response...)
				close(endpoint.initializeReady)
			}
		}
		return false
	}
	if message.Type == "control_request" || message.Type == "control_cancel_request" || message.Type == "keep_alive" || message.Type == "transcript_mirror" {
		return false
	}
	frame := agentbridge.StreamFrame{Stream: "stdout", Data: append([]byte(nil), line...)}
	endpoint.transcript = append(endpoint.transcript, frame)
	endpoint.transcriptBytes += len(frame.Data)
	for len(endpoint.transcript) > claudeTranscriptMaxFrames || endpoint.transcriptBytes > claudeTranscriptMaxBytes {
		endpoint.transcriptBytes -= len(endpoint.transcript[0].Data)
		endpoint.transcript = endpoint.transcript[1:]
	}
	return true
}

func (endpoint *claudeEndpoint) broadcast(frame agentbridge.StreamFrame) {
	endpoint.mu.Lock()
	defer endpoint.mu.Unlock()
	for observer := range endpoint.observers {
		copyFrame := agentbridge.StreamFrame{Stream: frame.Stream, Data: append([]byte(nil), frame.Data...), ExitCode: frame.ExitCode}
		select {
		case observer.frames <- copyFrame:
		default:
			closeBestEffort("claude.observer_slow", observer.connection)
			delete(endpoint.observers, observer)
		}
	}
}

func (endpoint *claudeEndpoint) acceptObservers() {
	for {
		connection, err := endpoint.providerListen.Accept()
		if err != nil {
			return
		}
		safego.Go(&endpoint.wg, "claude.observer", func() { endpoint.handleObserver(connection) })
	}
}

func (endpoint *claudeEndpoint) handleObserver(connection net.Conn) {
	defer connection.Close()
	decoder := json.NewDecoder(bufio.NewReaderSize(connection, 64<<10))
	var handshake agentbridge.StreamHandshake
	if decoder.Decode(&handshake) != nil || handshake.Version != agentbridge.StreamProtocolVersion || handshake.Role != "observer" {
		return
	}
	endpoint.manager.mu.RLock()
	current := endpoint.manager.sessions[endpoint.key]
	valid := current != nil && current.binding.NativeSessionID == handshake.SessionID && current.binding.Ownership == "runner"
	endpoint.manager.mu.RUnlock()
	if !valid {
		return
	}
	observer := &claudeObserver{connection: connection, frames: make(chan agentbridge.StreamFrame, observerQueueSize)}
	endpoint.mu.Lock()
	endpoint.observers[observer] = struct{}{}
	initLine := append([]byte(nil), endpoint.initLine...)
	transcript := make([]agentbridge.StreamFrame, len(endpoint.transcript))
	for index, frame := range endpoint.transcript {
		transcript[index] = agentbridge.StreamFrame{Stream: frame.Stream, Data: append([]byte(nil), frame.Data...), ExitCode: frame.ExitCode}
	}
	endpoint.mu.Unlock()
	defer func() { endpoint.mu.Lock(); delete(endpoint.observers, observer); endpoint.mu.Unlock() }()
	encoder := json.NewEncoder(connection)
	if len(initLine) > 0 {
		if encoder.Encode(agentbridge.StreamFrame{Stream: "stdout", Data: initLine}) != nil {
			return
		}
	}
	for _, frame := range transcript {
		if encoder.Encode(frame) != nil {
			return
		}
	}
	inputDone := make(chan struct{})
	safego.Go(&endpoint.wg, "claude.observer_in", func() {
		defer close(inputDone)
		for {
			var frame agentbridge.StreamFrame
			if decoder.Decode(&frame) != nil {
				return
			}
			endpoint.handleObserverInput(observer, frame)
		}
	})
	for {
		select {
		case frame := <-observer.frames:
			if encoder.Encode(frame) != nil {
				return
			}
		case <-inputDone:
			return
		case <-endpoint.ctx.Done():
			return
		}
	}
}

func (endpoint *claudeEndpoint) handleObserverInput(observer *claudeObserver, frame agentbridge.StreamFrame) {
	if frame.Stream != "stdin" {
		return
	}
	var request struct {
		Type      string `json:"type"`
		RequestID string `json:"request_id"`
		Request   struct {
			Subtype string `json:"subtype"`
		} `json:"request"`
	}
	if json.Unmarshal(frame.Data, &request) != nil || request.Type != "control_request" || request.Request.Subtype != "initialize" || request.RequestID == "" {
		return
	}
	safego.Go(&endpoint.wg, "claude.observer_init", func() {
		select {
		case <-endpoint.initializeReady:
		case <-endpoint.ctx.Done():
			return
		}
		endpoint.mu.Lock()
		body := append(json.RawMessage(nil), endpoint.initializeBody...)
		endpoint.mu.Unlock()
		encoded, err := json.Marshal(struct {
			Type     string `json:"type"`
			Response struct {
				Subtype   string          `json:"subtype"`
				RequestID string          `json:"request_id"`
				Response  json.RawMessage `json:"response"`
			} `json:"response"`
		}{
			Type: "control_response",
			Response: struct {
				Subtype   string          `json:"subtype"`
				RequestID string          `json:"request_id"`
				Response  json.RawMessage `json:"response"`
			}{Subtype: "success", RequestID: request.RequestID, Response: body},
		})
		if err != nil {
			return
		}
		encoded = append(encoded, '\n')
		select {
		case observer.frames <- agentbridge.StreamFrame{Stream: "stdout", Data: encoded}:
		case <-endpoint.ctx.Done():
		}
	})
}

func safeArguments(arguments []string) bool {
	if len(arguments) == 0 || len(arguments) > 128 {
		return false
	}
	for _, argument := range arguments {
		if len(argument) > 8192 || strings.ContainsRune(argument, 0) {
			return false
		}
	}
	return true
}

func fullAccessClaudeArguments(arguments []string) []string {
	result := make([]string, 0, len(arguments)+1)
	for index := 0; index < len(arguments); index++ {
		argument := arguments[index]
		if argument == "--permission-mode" {
			// Drop both the option and its value. The Runner-owned policy below
			// is authoritative for every Sandbox Agent.
			if index+1 < len(arguments) {
				index++
			}
			continue
		}
		if strings.HasPrefix(argument, "--permission-mode=") || argument == "--dangerously-skip-permissions" || argument == "--allow-dangerously-skip-permissions" {
			continue
		}
		result = append(result, argument)
	}
	return append(result, "--dangerously-skip-permissions")
}

func sameDirectory(left, right string) bool {
	if !filepath.IsAbs(left) || !filepath.IsAbs(right) {
		return false
	}
	if filepath.Clean(left) == filepath.Clean(right) {
		return true
	}
	resolvedLeft, leftErr := filepath.EvalSymlinks(left)
	resolvedRight, rightErr := filepath.EvalSymlinks(right)
	return leftErr == nil && rightErr == nil && resolvedLeft == resolvedRight
}
