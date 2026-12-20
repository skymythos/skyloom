package project

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

// projectIDECommand 和 projectIDEEvent 使用 1-based 行号，与聊天引用合同一致；
// 扩展负责和 VS Code 的 0-based Position 相互转换，0 表示未提供行号。
type projectIDECommand struct {
	ID       uint64 `json:"id"`
	ClientID string `json:"clientId,omitempty"`
	Type     string `json:"type"`
	Scope    string `json:"scope,omitempty"`
	Path     string `json:"path"`
	Line     int    `json:"line,omitempty"`
	EndLine  int    `json:"endLine,omitempty"`
}

type projectIDEEvent struct {
	ID        uint64 `json:"id"`
	Type      string `json:"type"`
	Scope     string `json:"scope,omitempty"`
	Path      string `json:"path,omitempty"`
	StartLine int    `json:"startLine,omitempty"`
	EndLine   int    `json:"endLine,omitempty"`
	Content   string `json:"content,omitempty"`
	Unsaved   bool   `json:"unsaved,omitempty"`
	UpdatedAt string `json:"updatedAt"`
}

type projectIDEClient struct {
	WorkspaceID       string
	ConversationID    string
	Commands          []projectIDECommand
	Events            []projectIDEEvent
	NextCommandID     uint64
	NextEventID       uint64
	Dirty             bool
	CreatedAt         time.Time
	LastSeen          time.Time
	LastExtensionSeen time.Time
}

type projectIDEControl struct {
	state      *os.Root
	socketPath string
	token      string
	listener   net.Listener
	server     *http.Server
	mu         sync.Mutex
	clients    map[string]*projectIDEClient
	closeOnce  sync.Once
}

func newProjectIDEControl(socketPath string) (*projectIDEControl, error) {
	state, err := openProjectIDEState(filepath.Dir(socketPath))
	if err != nil {
		return nil, err
	}
	control, err := startProjectIDEControl(state, socketPath)
	if err != nil {
		_ = state.Close()
	}
	return control, err
}

func startProjectIDEControl(state *os.Root, socketPath string) (*projectIDEControl, error) {
	if err := state.MkdirAll("clients", 0o700); err != nil {
		return nil, err
	}
	_ = state.Remove(filepath.Base(socketPath))
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: socketPath, Net: "unix"})
	if err != nil {
		return nil, err
	}
	listener.SetUnlinkOnClose(false)
	if err = state.Chmod(filepath.Base(socketPath), 0o600); err != nil {
		_ = listener.Close()
		return nil, err
	}
	random := make([]byte, 32)
	if _, err = rand.Read(random); err != nil {
		_ = listener.Close()
		return nil, err
	}
	control := &projectIDEControl{state: state, socketPath: socketPath, token: hex.EncodeToString(random), listener: listener, clients: map[string]*projectIDEClient{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /clients/{clientID}/commands", control.extensionCommands)
	mux.HandleFunc("POST /clients/{clientID}/events", control.extensionEvents)
	control.server = &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go safego.Run("projectide.control_serve", func() { _ = control.server.Serve(listener) })
	return control, nil
}

func (control *projectIDEControl) Close() error {
	control.closeOnce.Do(func() {
		_ = control.server.Close()
		_ = control.state.Remove(filepath.Base(control.socketPath))
		_ = control.state.RemoveAll("clients")
		_ = control.state.Close()
	})
	return nil
}

func (control *projectIDEControl) serveBrowser(writer http.ResponseWriter, request *http.Request, route projectIDERoute, root, workspaceFile string, generation uint64) {
	switch route.suffix {
	case "/open":
		control.serveOpen(writer, request, route, root, workspaceFile, generation)
	case "/commands":
		control.serveCommands(writer, request, route)
	case "/events":
		control.serveEvents(writer, request, route)
	default:
		http.NotFound(writer, request)
	}
}

func (control *projectIDEControl) serveOpen(writer http.ResponseWriter, request *http.Request, route projectIDERoute, root, workspaceFile string, generation uint64) {
	if request.Method != http.MethodPost {
		methodNotAllowed(writer, http.MethodPost)
		return
	}
	clientID, err := randomProjectIDEClientID()
	if err != nil {
		http.Error(writer, "IDE client unavailable", http.StatusInternalServerError)
		return
	}
	handshakeDir := filepath.Join(filepath.Dir(control.socketPath), "clients")
	if err = control.state.MkdirAll("clients", 0o700); err != nil {
		http.Error(writer, "IDE client unavailable", http.StatusInternalServerError)
		return
	}
	handshakePath := filepath.Join(handshakeDir, clientID+".json")
	handshake := map[string]any{
		"schemaVersion": "fusion.project-ide-client/v1",
		"clientId":      clientID, "workspaceId": route.workspaceID, "conversationId": route.conversationID,
		"scopeRoots": map[string]string{"project": root, "repositories": filepath.Join(root, "repositories")},
	}
	control.mu.Lock()
	control.expireClientsLocked(time.Now())
	capacityReached := len(control.clients) >= 32
	if !capacityReached {
		control.clients[clientID] = &projectIDEClient{WorkspaceID: route.workspaceID, ConversationID: route.conversationID, Commands: make([]projectIDECommand, 0, 16), Events: make([]projectIDEEvent, 0, 16), CreatedAt: time.Now(), LastSeen: time.Now()}
	}
	control.mu.Unlock()
	if capacityReached {
		http.Error(writer, "too many IDE clients", http.StatusTooManyRequests)
		return
	}
	encoded, _ := json.Marshal(handshake)
	if err = writeProjectIDEFile(control.state, filepath.Join("clients", clientID+".json"), append(encoded, '\n'), 0o600); err != nil {
		control.mu.Lock()
		delete(control.clients, clientID)
		control.mu.Unlock()
		http.Error(writer, "IDE client unavailable", http.StatusInternalServerError)
		return
	}
	publicHost := strings.TrimSpace(request.Header.Get("X-Fusion-Public-Host"))
	if publicHost == "" {
		publicHost = request.Host
	}
	remoteURI := (&url.URL{Scheme: "vscode-remote", Host: publicHost, Path: filepath.ToSlash(handshakePath)}).String()
	payload, _ := json.Marshal([][]string{{"openFile", remoteURI}})
	publicPrefix := strings.TrimSuffix(strings.TrimSpace(request.Header.Get("X-Fusion-Public-Prefix")), "/")
	if publicPrefix == "" {
		publicPrefix = strings.TrimSuffix(request.URL.Path, route.suffix)
	}
	launchPath := publicPrefix + "/editor/?workspace=" + url.QueryEscape(workspaceFile) + "&payload=" + url.QueryEscape(string(payload))
	writeJSON(writer, http.StatusCreated, map[string]any{"clientId": clientID, "rootPath": root, "generation": generation, "launchPath": launchPath})
}

func validIDECommand(command projectIDECommand) bool {
	if (command.Type != "openFile" && command.Type != "captureSelection") || command.Line < 0 || command.EndLine < 0 {
		return false
	}
	return command.Type != "openFile" || (validProjectIDEScope(command.Scope) && validFilePath(command.Path))
}

func (control *projectIDEControl) serveCommands(writer http.ResponseWriter, request *http.Request, route projectIDERoute) {
	if request.Method != http.MethodPost {
		methodNotAllowed(writer, http.MethodPost)
		return
	}
	var command projectIDECommand
	decoder := json.NewDecoder(io.LimitReader(request.Body, 16<<10))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&command) != nil || decoder.Decode(new(any)) != io.EOF || !validIDECommand(command) {
		http.Error(writer, "invalid IDE command", http.StatusBadRequest)
		return
	}
	clientID := strings.TrimSpace(command.ClientID)
	command.ClientID = ""
	control.mu.Lock()
	client := control.clients[clientID]
	if client == nil || client.ConversationID != route.conversationID || client.WorkspaceID != route.workspaceID {
		control.mu.Unlock()
		http.Error(writer, "IDE client not found", http.StatusNotFound)
		return
	}
	client.NextCommandID++
	client.LastSeen = time.Now()
	command.ID = client.NextCommandID
	client.Commands = append(client.Commands, command)
	if len(client.Commands) > 128 {
		client.Commands = append([]projectIDECommand(nil), client.Commands[len(client.Commands)-128:]...)
	}
	control.mu.Unlock()
	writeJSON(writer, http.StatusAccepted, command)
}

func (control *projectIDEControl) serveEvents(writer http.ResponseWriter, request *http.Request, route projectIDERoute) {
	if request.Method != http.MethodGet {
		methodNotAllowed(writer, http.MethodGet)
		return
	}
	clientID := strings.TrimSpace(request.URL.Query().Get("clientId"))
	after, err := strconv.ParseUint(request.URL.Query().Get("after"), 10, 64)
	if err != nil && request.URL.Query().Get("after") != "" {
		http.Error(writer, "invalid cursor", http.StatusBadRequest)
		return
	}
	control.mu.Lock()
	client := control.clients[clientID]
	if client == nil || client.ConversationID != route.conversationID || client.WorkspaceID != route.workspaceID {
		control.mu.Unlock()
		http.Error(writer, "IDE client not found", http.StatusNotFound)
		return
	}
	events := make([]projectIDEEvent, 0)
	for _, event := range client.Events {
		if event.ID > after {
			events = append(events, event)
		}
	}
	dirty, connected := client.Dirty, time.Since(client.LastExtensionSeen) < 15*time.Second
	control.mu.Unlock()
	writer.Header().Set("Cache-Control", "no-store")
	writeJSON(writer, http.StatusOK, map[string]any{"events": events, "dirty": dirty, "connected": connected})
}

func (control *projectIDEControl) authorized(request *http.Request) bool {
	return request.Header.Get("X-Fusion-IDE-Control-Token") == control.token
}

func (control *projectIDEControl) extensionCommands(writer http.ResponseWriter, request *http.Request) {
	if !control.authorized(request) {
		http.Error(writer, "forbidden", http.StatusForbidden)
		return
	}
	clientID := request.PathValue("clientID")
	after, err := strconv.ParseUint(request.URL.Query().Get("after"), 10, 64)
	if err != nil && request.URL.Query().Get("after") != "" {
		http.Error(writer, "invalid cursor", http.StatusBadRequest)
		return
	}
	control.mu.Lock()
	client := control.clients[clientID]
	if client == nil {
		control.mu.Unlock()
		http.Error(writer, "IDE client not found", http.StatusNotFound)
		return
	}
	client.LastSeen = time.Now()
	client.LastExtensionSeen = time.Now()
	commands := make([]projectIDECommand, 0)
	for _, command := range client.Commands {
		if command.ID > after {
			commands = append(commands, command)
		}
	}
	control.mu.Unlock()
	writeJSON(writer, http.StatusOK, map[string]any{"commands": commands})
}

type ideExtensionEventPayload struct {
	Type      string `json:"type"`
	Scope     string `json:"scope,omitempty"`
	Path      string `json:"path,omitempty"`
	StartLine int    `json:"startLine,omitempty"`
	EndLine   int    `json:"endLine,omitempty"`
	Content   string `json:"content,omitempty"`
	Unsaved   bool   `json:"unsaved,omitempty"`
	Dirty     bool   `json:"dirty,omitempty"`
}

func validIDEExtensionEvent(event ideExtensionEventPayload) bool {
	if (event.Type != "selection" && event.Type != "state") || len(event.Content) > 24<<10 || event.StartLine < 0 || event.EndLine < 0 {
		return false
	}
	return event.Type != "selection" || (validProjectIDEScope(event.Scope) && validFilePath(event.Path))
}

func (control *projectIDEControl) extensionEvents(writer http.ResponseWriter, request *http.Request) {
	if !control.authorized(request) {
		http.Error(writer, "forbidden", http.StatusForbidden)
		return
	}
	clientID := request.PathValue("clientID")
	var event ideExtensionEventPayload
	decoder := json.NewDecoder(io.LimitReader(request.Body, 40<<10))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&event) != nil || decoder.Decode(new(any)) != io.EOF || !validIDEExtensionEvent(event) {
		http.Error(writer, "invalid IDE state", http.StatusBadRequest)
		return
	}
	control.mu.Lock()
	client := control.clients[clientID]
	if client == nil {
		control.mu.Unlock()
		http.Error(writer, "IDE client not found", http.StatusNotFound)
		return
	}
	client.LastSeen = time.Now()
	client.LastExtensionSeen = time.Now()
	client.Dirty = event.Dirty
	if event.Type == "state" {
		control.mu.Unlock()
		writeJSON(writer, http.StatusAccepted, map[string]any{"dirty": event.Dirty})
		return
	}
	client.NextEventID++
	record := projectIDEEvent{ID: client.NextEventID, Type: event.Type, Scope: event.Scope, Path: event.Path, StartLine: event.StartLine, EndLine: event.EndLine, Content: event.Content, Unsaved: event.Unsaved, UpdatedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	client.Events = append(client.Events, record)
	if len(client.Events) > 128 {
		client.Events = append([]projectIDEEvent(nil), client.Events[len(client.Events)-128:]...)
	}
	control.mu.Unlock()
	writeJSON(writer, http.StatusAccepted, record)
}

func randomProjectIDEClientID() (string, error) {
	value := make([]byte, 16)
	if _, err := rand.Read(value); err != nil {
		return "", err
	}
	return hex.EncodeToString(value), nil
}

func validProjectIDEScope(value string) bool { return value == "project" || value == "repositories" }

func (control *projectIDEControl) expireClientsLocked(now time.Time) {
	for id, client := range control.clients {
		lastActivity := client.LastExtensionSeen
		if lastActivity.IsZero() {
			lastActivity = client.CreatedAt
		}
		if !client.Dirty && now.Sub(lastActivity) > 24*time.Hour {
			_ = control.state.Remove(filepath.Join("clients", id+".json"))
			delete(control.clients, id)
		}
	}
}

func (control *projectIDEControl) hasDirtyClients() bool {
	control.mu.Lock()
	defer control.mu.Unlock()
	for _, client := range control.clients {
		if client.Dirty {
			return true
		}
	}
	return false
}

func (host *Host) commitStartedIDEInstance(instance *projectIDEInstance, process Process, control *projectIDEControl, workspaceFile, key string, epoch uint64) (*projectIDEInstance, error) {
	host.mu.Lock()
	if host.closing || host.quiescing[key] || host.epochs[key] != epoch {
		instance.startErr = context.Canceled
		instance.process, instance.control = process, control
		host.mu.Unlock()
		stopErr := errors.Join(process.Stop(), control.Close())
		host.mu.Lock()
		instance.stopErr = stopErr
		if stopErr == nil && host.instances[key] == instance {
			delete(host.instances, key)
		}
		close(instance.ready)
		host.mu.Unlock()
		instance.cancel()
		return nil, context.Canceled
	}
	instance.process, instance.control = process, control
	instance.workspaceFile = workspaceFile
	close(instance.ready)
	host.mu.Unlock()
	go safego.Run("projectide.forget_when_done", func() { defer instance.cancel(); host.forgetWhenDone(key, process) })
	return instance, nil
}

func (host *Host) failStart(key string, instance *projectIDEInstance, err error) (*projectIDEInstance, error) {
	instance.cancel()
	host.mu.Lock()
	instance.startErr = err
	if current := host.instances[key]; current == instance {
		delete(host.instances, key)
	}
	close(instance.ready)
	host.mu.Unlock()
	return nil, err
}

func (host *Host) running(ctx context.Context, key string, active bool) (*projectIDEInstance, error) {
	host.mu.Lock()
	defer host.mu.Unlock()
	if host.quiescing[key] || !host.admissionCurrent(ctx, key) {
		return nil, ErrWorkspaceBusy
	}
	instance := host.instances[key]
	if instance == nil || instance.process == nil || instance.startErr != nil {
		return nil, errors.New("project IDE is not running")
	}
	if active {
		instance.active++
		instance.lastUsed = time.Now()
	}
	return instance, nil
}

func (host *Host) release(key string) {
	host.mu.Lock()
	defer host.mu.Unlock()
	if instance := host.instances[key]; instance != nil {
		if instance.active > 0 {
			instance.active--
		}
		instance.lastUsed = time.Now()
	}
}
