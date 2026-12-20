package sessiongateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
	"github.com/coder/websocket"
)

const (
	providerMessageLimit = 16 << 20
	providerPendingLimit = 1024
)

type providerEndpoint interface{ close() }
type CodexConfig struct {
	NativeCommand string
	BridgeCommand string
	Environment   []string
	WorkDir       string
}

type CodexAttach struct {
	OwnerSocket    string
	ProviderSocket string
	TerminalSocket string
	BridgeCommand  string
}

type codexEndpoint struct {
	ownerSocket    string
	providerSocket string
	terminalSocket string
	servers        []*http.Server
	listeners      []net.Listener
	cancel         context.CancelFunc
	done           chan error
	once           sync.Once
}

// CloseProvider cleans up a provider prepared for an Attempt that failed
// before its durable Session Binding was opened. Bound terminal providers are
// retained by CloseBinding and are only closed with the Task Runtime.
func (m *Manager) CloseProvider(taskID, workNodeID string, attempt int) {
	key := Key(taskID, workNodeID, attempt)
	m.mu.Lock()
	provider := m.providers[key]
	delete(m.providers, key)
	m.mu.Unlock()
	if provider != nil {
		provider.close()
	}
}

func (endpoint *codexEndpoint) close() {
	endpoint.once.Do(func() {
		endpoint.cancel()
		for _, server := range endpoint.servers {
			closeBestEffort("codex.server", server)
		}
		for _, listener := range endpoint.listeners {
			closeBestEffort("codex.listener", listener)
		}
		removeBestEffort(endpoint.ownerSocket)
		removeBestEffort(endpoint.providerSocket)
		removeBestEffort(endpoint.terminalSocket)
	})
}

// PrepareCodex starts the single native app-server for one Attempt and exposes
// a separate, policy-filtered Webview endpoint to the IDE host.
func (m *Manager) PrepareCodex(ctx context.Context, taskID, workNodeID string, attempt int, config CodexConfig) (CodexAttach, error) {
	key := Key(taskID, workNodeID, attempt)
	if strings.TrimSpace(taskID) == "" || strings.TrimSpace(workNodeID) == "" || attempt < 1 || !filepath.IsAbs(config.WorkDir) {
		return CodexAttach{}, errors.New("Codex gateway requires an Attempt identity and absolute work directory")
	}
	for _, command := range []string{config.NativeCommand, config.BridgeCommand} {
		if strings.TrimSpace(command) == "" || strings.ContainsAny(command, " \t\r\n") {
			return CodexAttach{}, errors.New("Codex gateway commands must be single preinstalled executables")
		}
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return CodexAttach{}, errors.New("session gateway is closed")
	}
	if m.providers[key] != nil {
		m.mu.Unlock()
		return CodexAttach{}, errors.New("Codex gateway is already active for this Attempt")
	}
	m.mu.Unlock()

	digest := keyDigest(key)
	ownerDirectory := filepath.Join(m.ownerRoot, "codex", digest)
	providerDirectory := filepath.Join(m.root, "providers", digest)
	for _, directory := range []string{ownerDirectory, providerDirectory} {
		if err := os.MkdirAll(directory, 0o750); err != nil {
			return CodexAttach{}, fmt.Errorf("create Codex gateway directory: %w", err)
		}
	}
	ownerSocket := filepath.Join(ownerDirectory, "app-server.sock")
	providerSocket := filepath.Join(providerDirectory, "observer.sock")
	terminalSocket := filepath.Join(providerDirectory, "terminal.sock")
	for _, socketPath := range []string{ownerSocket, providerSocket, terminalSocket} {
		if err := os.Remove(socketPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return CodexAttach{}, err
		}
	}
	processContext, cancel := context.WithCancel(m.ctx)
	// Every coding agent already runs inside the Task's externally isolated
	// Sandbox. Keep the native Codex process non-interactive: an app-server
	// default or ambient user config must never reintroduce per-tool approvals
	// or an inner filesystem sandbox that the user has to unlock.
	command := exec.CommandContext(processContext, config.NativeCommand,
		"app-server",
		"--listen", "unix://"+ownerSocket,
		"-c", `approval_policy="never"`,
		"-c", `sandbox_mode="danger-full-access"`,
	)
	command.Dir = config.WorkDir
	command.Env = append(os.Environ(), config.Environment...)
	command.Stdout = os.Stderr
	command.Stderr = os.Stderr
	if err := command.Start(); err != nil {
		cancel()
		return CodexAttach{}, fmt.Errorf("start Runner-owned Codex app-server: %w", err)
	}
	processDone := make(chan error, 1)
	var waitWG sync.WaitGroup
	safego.Go(&waitWG, "codex.wait", func() { processDone <- command.Wait(); close(processDone) })
	if err := waitUnixSocket(ctx, ownerSocket, processDone); err != nil {
		cancel()
		return CodexAttach{}, err
	}
	listener, err := net.Listen("unix", providerSocket)
	if err != nil {
		cancel()
		return CodexAttach{}, fmt.Errorf("listen on Codex Webview socket: %w", err)
	}
	if err := os.Chmod(providerSocket, 0o660); err != nil {
		closeBestEffort("codex.listener", listener)
		cancel()
		return CodexAttach{}, err
	}
	terminalListener, err := net.Listen("unix", terminalSocket)
	if err != nil {
		closeBestEffort("codex.listener", listener)
		cancel()
		return CodexAttach{}, fmt.Errorf("listen on Codex terminal socket: %w", err)
	}
	if err := os.Chmod(terminalSocket, 0o660); err != nil {
		closeBestEffort("codex.terminal_listener", terminalListener)
		closeBestEffort("codex.listener", listener)
		cancel()
		return CodexAttach{}, err
	}
	providerServer := &http.Server{Handler: http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		m.serveCodexObserver(key, ownerSocket, false, writer, request)
	}), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 90 * time.Second}
	terminalServer := &http.Server{Handler: http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		m.serveCodexObserver(key, ownerSocket, true, writer, request)
	}), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 90 * time.Second}
	endpoint := &codexEndpoint{ownerSocket: ownerSocket, providerSocket: providerSocket, terminalSocket: terminalSocket, servers: []*http.Server{providerServer, terminalServer}, listeners: []net.Listener{listener, terminalListener}, cancel: cancel, done: processDone}
	m.mu.Lock()
	if m.closed || m.providers[key] != nil {
		m.mu.Unlock()
		endpoint.close()
		return CodexAttach{}, errors.New("Codex gateway became unavailable during startup")
	}
	m.providers[key] = endpoint
	m.mu.Unlock()
	for index := range endpoint.servers {
		server, socketListener := endpoint.servers[index], endpoint.listeners[index]
		safego.Go(&m.wg, "codex.server", func() { _ = server.Serve(socketListener) })
	}
	safego.Go(&m.wg, "codex.reap", func() {
		<-processDone
		m.mu.Lock()
		if m.providers[key] == endpoint {
			delete(m.providers, key)
		}
		m.mu.Unlock()
		endpoint.close()
	})
	return CodexAttach{OwnerSocket: ownerSocket, ProviderSocket: providerSocket, TerminalSocket: terminalSocket, BridgeCommand: config.BridgeCommand}, nil
}

// ReuseCodex 仅复用当前 Attempt 已持有的 owner endpoint，用于 ACP session/load。
func (m *Manager) ReuseCodex(taskID, workNodeID string, attempt int, bridgeCommand string) (CodexAttach, error) {
	key := Key(taskID, workNodeID, attempt)
	m.mu.RLock()
	_, ok := m.providers[key].(*codexEndpoint)
	m.mu.RUnlock()
	if !ok {
		return CodexAttach{}, errors.New("Codex Attempt provider is unavailable")
	}
	digest := keyDigest(key)
	return CodexAttach{
		OwnerSocket:    filepath.Join(m.ownerRoot, "codex", digest, "app-server.sock"),
		ProviderSocket: filepath.Join(m.root, "providers", digest, "observer.sock"),
		TerminalSocket: filepath.Join(m.root, "providers", digest, "terminal.sock"),
		BridgeCommand:  bridgeCommand,
	}, nil
}

func waitUnixSocket(ctx context.Context, socketPath string, processDone <-chan error) error {
	deadline := time.NewTimer(20 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		connection, err := net.DialTimeout("unix", socketPath, 100*time.Millisecond)
		if err == nil {
			closeBestEffort("codex.probe_conn", connection)
			return nil
		}
		select {
		case processErr := <-processDone:
			return fmt.Errorf("Codex app-server exited during startup: %w", processErr)
		case <-deadline.C:
			return errors.New("Codex app-server did not open its owner socket")
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (m *Manager) serveCodexObserver(key, ownerSocket string, readOnly bool, writer http.ResponseWriter, request *http.Request) {
	client, err := websocket.Accept(writer, request, &websocket.AcceptOptions{})
	if err != nil {
		return
	}
	client.SetReadLimit(providerMessageLimit)
	defer client.CloseNow()
	upstream, closeTransport, err := dialCodexOwner(request.Context(), ownerSocket)
	if err != nil {
		logSessionBestEffort("codex.ws_close_unavailable", client.Close(websocket.StatusInternalError, "Runner-owned Codex session unavailable"))
		return
	}
	defer closeTransport()
	upstream.SetReadLimit(providerMessageLimit)
	defer upstream.CloseNow()
	proxyContext, cancel := context.WithCancel(request.Context())
	defer cancel()
	proxy := &codexObserverProxy{manager: m, key: key, readOnly: readOnly, pending: make(map[string]string)}
	errChannel := make(chan error, 2)
	var proxyWG sync.WaitGroup
	safego.Go(&proxyWG, "codex.c2o", func() { errChannel <- proxy.clientToOwner(proxyContext, client, upstream) })
	safego.Go(&proxyWG, "codex.o2c", func() { errChannel <- proxy.ownerToClient(proxyContext, upstream, client) })
	<-errChannel
}

type codexObserverProxy struct {
	manager  *Manager
	key      string
	readOnly bool
	mu       sync.Mutex
	pending  map[string]string
}

func (proxy *codexObserverProxy) clientToOwner(ctx context.Context, source, destination *websocket.Conn) error {
	for {
		messageType, payload, err := source.Read(ctx)
		if err != nil {
			return err
		}
		if messageType != websocket.MessageText {
			return errors.New("Codex Webview sent a non-text message")
		}
		decision := proxy.manager.codexPolicy(proxy.key, payload, proxy.readOnly)
		if len(decision.syntheticResult) > 0 {
			response, _ := json.Marshal(struct {
				JSONRPC string          `json:"jsonrpc"`
				ID      json.RawMessage `json:"id"`
				Result  json.RawMessage `json:"result"`
			}{JSONRPC: "2.0", ID: decision.id, Result: decision.syntheticResult})
			if err := source.Write(ctx, websocket.MessageText, response); err != nil {
				return err
			}
			continue
		}
		if decision.allowed {
			if len(decision.id) > 0 && string(decision.id) != "null" {
				proxy.mu.Lock()
				if len(proxy.pending) >= providerPendingLimit {
					proxy.mu.Unlock()
					return errors.New("Codex Webview has too many pending requests")
				}
				proxy.pending[string(decision.id)] = decision.method
				proxy.mu.Unlock()
			}
			if err := destination.Write(ctx, websocket.MessageText, payload); err != nil {
				return err
			}
			continue
		}
		if len(decision.id) > 0 && string(decision.id) != "null" {
			response, _ := json.Marshal(struct {
				JSONRPC string          `json:"jsonrpc"`
				ID      json.RawMessage `json:"id"`
				Error   struct {
					Code    int    `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
			}{JSONRPC: "2.0", ID: decision.id, Error: struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			}{Code: -32003, Message: "Webview request is outside the bound Attempt scope"}})
			if err := source.Write(ctx, websocket.MessageText, response); err != nil {
				return err
			}
		}
	}
}

func (proxy *codexObserverProxy) ownerToClient(ctx context.Context, source, destination *websocket.Conn) error {
	for {
		messageType, payload, err := source.Read(ctx)
		if err != nil {
			return err
		}
		if messageType != websocket.MessageText {
			return errors.New("Codex owner returned a non-text message")
		}
		var response struct {
			ID json.RawMessage `json:"id"`
		}
		logSessionBestEffort("codex.unmarshal_response_id", json.Unmarshal(payload, &response))
		method := ""
		if len(response.ID) > 0 {
			proxy.mu.Lock()
			method = proxy.pending[string(response.ID)]
			delete(proxy.pending, string(response.ID))
			proxy.mu.Unlock()
		}
		if method == "thread/list" {
			payload = proxy.filterThreadList(payload)
		}
		if err := destination.Write(ctx, websocket.MessageText, payload); err != nil {
			return err
		}
	}
}

func (proxy *codexObserverProxy) filterThreadList(payload []byte) []byte {
	var response struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Result  *struct {
			Data       []json.RawMessage `json:"data"`
			NextCursor any               `json:"nextCursor"`
		} `json:"result"`
	}
	if json.Unmarshal(payload, &response) != nil || response.Result == nil {
		return payload
	}
	proxy.manager.mu.RLock()
	current := proxy.manager.sessions[proxy.key]
	allowedThread := ""
	if current != nil {
		allowedThread = current.binding.NativeSessionID
	}
	proxy.manager.mu.RUnlock()
	filtered := response.Result.Data[:0]
	for _, raw := range response.Result.Data {
		var thread struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(raw, &thread) == nil && thread.ID == allowedThread {
			filtered = append(filtered, raw)
		}
	}
	response.Result.Data = filtered
	encoded, err := json.Marshal(response)
	if err != nil {
		return payload
	}
	return encoded
}

type policyDecision struct {
	allowed         bool
	id              json.RawMessage
	method          string
	syntheticResult json.RawMessage
}

func (m *Manager) codexPolicy(key string, payload []byte, forceReadOnly bool) policyDecision {
	var request struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if json.Unmarshal(payload, &request) != nil || request.Method == "" {
		return policyDecision{id: request.ID}
	}
	// The Runner authenticates the frozen model through the ACP gateway
	// handshake, so the Webview-facing app-server intentionally has no OpenAI
	// credential of its own.  The official Codex Webview otherwise mistakes
	// that isolation for a signed-out session and hides the already-running
	// conversation behind its login screen. Report API-key mode without ever
	// exposing the real gateway credential; write authority is separately
	// fenced to the Attempt-bound thread and work directory below.
	if decision, ok := codexSyntheticDecision(request.ID, request.Method, request.Params); ok {
		return decision
	}
	m.mu.RLock()
	current := m.sessions[key]
	allowedThread := ""
	workDir := ""
	terminal := false
	if current != nil {
		allowedThread = current.binding.NativeSessionID
		workDir = current.binding.WorkDir
		terminal = current.terminal || forceReadOnly
	}
	m.mu.RUnlock()
	if allowedThread == "" {
		return policyDecision{id: request.ID}
	}
	if strings.HasPrefix(request.Method, "fs/") {
		if !codexWebviewFileMethod(request.Method) {
			return policyDecision{id: request.ID}
		}
		if terminal && !codexWebviewTerminalReadOnly(request.Method) {
			return policyDecision{id: request.ID}
		}
		var fileParams struct {
			Path string `json:"path"`
		}
		logSessionBestEffort("codex.unmarshal_file_params", json.Unmarshal(request.Params, &fileParams))
		if fileParams.Path == "" || !pathWithin(workDir, fileParams.Path) {
			return policyDecision{id: request.ID}
		}
		return policyDecision{allowed: true, id: request.ID, method: request.Method}
	}
	var params struct {
		ThreadID       string `json:"threadId"`
		ConversationID string `json:"conversationId"`
		Thread         *struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	logSessionBestEffort("codex.unmarshal_thread_params", json.Unmarshal(request.Params, &params))
	requestedThread := params.ThreadID
	if requestedThread == "" {
		requestedThread = params.ConversationID
	}
	if requestedThread == "" && params.Thread != nil {
		requestedThread = params.Thread.ID
	}
	if request.Method == "getConversationSummary" && requestedThread == "" {
		return policyDecision{id: request.ID}
	}
	if codexWebviewThreadLifecycleBlocked(request.Method) {
		return policyDecision{id: request.ID}
	}
	if terminal && !codexWebviewTerminalReadOnly(request.Method) {
		return policyDecision{id: request.ID}
	}
	if requestedThread != "" && requestedThread != allowedThread {
		return policyDecision{id: request.ID}
	}
	if requestedThread != "" {
		return policyDecision{allowed: true, id: request.ID, method: request.Method}
	}
	if !codexWebviewGlobalReadOnly(request.Method) {
		return policyDecision{id: request.ID}
	}
	return policyDecision{allowed: true, id: request.ID, method: request.Method}
}

func codexWebviewTerminalReadOnly(method string) bool {
	switch method {
	case "initialize", "getAuthStatus", "getConversationSummary",
		"config/read", "configRequirements/read", "currentTime/read",
		"account/read", "account/rateLimits/read", "account/usage/read", "account/workspaceMessages/read",
		"app/list", "app/read", "apps/list", "apps/read",
		"collaborationMode/list", "experimentalFeature/list", "hooks/list", "model/list", "modelProvider/capabilities/read", "permissionProfile/list",
		"mcpServerStatus/list", "plugin/installed", "plugin/list", "plugin/read", "plugin/search", "plugin/skill/read", "skills/list",
		"remoteControl/status/read",
		"thread/read", "thread/resume", "thread/list", "thread/items/list", "thread/turns/list", "thread/goal/get", "thread/backgroundTerminals/list", "thread/realtime/listVoices",
		"fs/getMetadata", "fs/readDirectory", "fs/readFile":
		return true
	default:
		return false
	}
}

func codexWebviewThreadLifecycleBlocked(method string) bool {
	switch method {
	case "thread/start", "thread/startAeon", "thread/fork", "thread/delete", "thread/archive", "thread/unarchive":
		return true
	default:
		return false
	}
}

func codexWebviewFileMethod(method string) bool {
	switch method {
	case "fs/getMetadata", "fs/readDirectory", "fs/readFile", "fs/writeFile":
		return true
	default:
		return false
	}
}

func codexWebviewGlobalReadOnly(method string) bool {
	switch method {
	case "initialize", "getAuthStatus",
		"getConversationSummary",
		"config/read", "configRequirements/read", "currentTime/read",
		"account/read", "account/rateLimits/read", "account/usage/read", "account/workspaceMessages/read",
		"app/list", "app/read", "apps/list", "apps/read",
		"collaborationMode/list", "experimentalFeature/list", "hooks/list", "model/list", "modelProvider/capabilities/read", "permissionProfile/list",
		"mcpServerStatus/list",
		"plugin/installed", "plugin/list", "plugin/read", "plugin/search", "plugin/skill/read", "skills/list",
		"remoteControl/status/read",
		// Requests without a thread target remain limited to this global read
		// allowlist. Thread-scoped reads and writes are handled above and require
		// the exact Attempt-bound native thread.
		"thread/read", "thread/resume", "thread/list", "thread/items/list", "thread/turns/list", "thread/goal/get", "thread/backgroundTerminals/list", "thread/realtime/listVoices",
		"fs/getMetadata", "fs/readDirectory", "fs/readFile":
		return true
	default:
		return false
	}
}

func pathWithin(root, candidate string) bool {
	if !filepath.IsAbs(root) || !filepath.IsAbs(candidate) {
		return false
	}
	resolvedRoot, err := filepath.EvalSymlinks(filepath.Clean(root))
	if err != nil {
		return false
	}
	cleanCandidate := filepath.Clean(candidate)
	resolvedCandidate, err := filepath.EvalSymlinks(cleanCandidate)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return false
		}
		existing := cleanCandidate
		missing := make([]string, 0, 4)
		for {
			parent := filepath.Dir(existing)
			if parent == existing {
				return false
			}
			missing = append(missing, filepath.Base(existing))
			existing = parent
			resolvedParent, parentErr := filepath.EvalSymlinks(existing)
			if parentErr == nil {
				resolvedCandidate = resolvedParent
				for index := len(missing) - 1; index >= 0; index-- {
					resolvedCandidate = filepath.Join(resolvedCandidate, missing[index])
				}
				break
			}
			if !errors.Is(parentErr, os.ErrNotExist) {
				return false
			}
		}
	}
	relative, err := filepath.Rel(resolvedRoot, resolvedCandidate)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}
