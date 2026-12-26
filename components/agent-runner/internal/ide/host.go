package ide

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

const routePrefix = "/runtime-ide/"

type Config struct {
	BindingRoot   string
	RuntimeRoot   string
	WorktreeRoot  string
	ExtensionsDir string
	AgentBridge   string
	InternalToken string
	IdleTTL       time.Duration
	Launcher      Launcher
}

type Launcher interface {
	Launch(context.Context, runnerv1.SessionBinding, LaunchConfig) (Process, error)
}

type LaunchConfig struct {
	SocketPath    string
	UserDataDir   string
	ExtensionsDir string
	Environment   []string
}

type Process interface {
	Transport() http.RoundTripper
	Stop() error
	Done() <-chan error
}

type instance struct {
	process  Process
	lastUsed time.Time
	active   int
}

type Host struct {
	config Config
	ctx    context.Context
	cancel context.CancelFunc
	mu     sync.Mutex
	items  map[string]*instance
}

func New(config Config) (*Host, error) {
	if !filepath.IsAbs(config.BindingRoot) || !filepath.IsAbs(config.RuntimeRoot) || !filepath.IsAbs(config.WorktreeRoot) || !filepath.IsAbs(config.ExtensionsDir) {
		return nil, errors.New("binding, runtime, worktree and extensions directories must be absolute")
	}
	if config.Launcher == nil {
		return nil, errors.New("code-server launcher is required")
	}
	if strings.TrimSpace(config.InternalToken) == "" {
		return nil, errors.New("IDE internal token is required")
	}
	if config.IdleTTL <= 0 {
		config.IdleTTL = 30 * time.Minute
	}
	if strings.TrimSpace(config.AgentBridge) == "" {
		config.AgentBridge = "/app/fusion-agent-bridge"
	}
	if err := os.MkdirAll(config.RuntimeRoot, 0o750); err != nil {
		return nil, fmt.Errorf("create IDE runtime root: %w", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Host{config: config, ctx: ctx, cancel: cancel, items: make(map[string]*instance)}, nil
}

func (h *Host) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	if request.URL.Path == "/healthz" {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte("{\"status\":\"ok\"}\n"))
		return
	}
	route, err := parseRoute(request.URL.Path)
	if err != nil {
		http.NotFound(writer, request)
		return
	}
	if !h.authorized(request, route) {
		http.Error(writer, "IDE proxy authorization required", http.StatusUnauthorized)
		return
	}
	binding, err := h.binding(route)
	if err != nil {
		status := http.StatusConflict
		if errors.Is(err, os.ErrNotExist) {
			status = http.StatusNotFound
		}
		http.Error(writer, err.Error(), status)
		return
	}
	if route.suffix == "/__fusion/readiness" {
		h.serveReadiness(writer, binding)
		return
	}
	item, err := h.acquire(request.Context(), binding)
	if err != nil {
		http.Error(writer, "IDE unavailable: "+err.Error(), http.StatusServiceUnavailable)
		return
	}
	defer h.release(route.key())

	prefix := strings.TrimSpace(request.Header.Get("X-Fusion-Public-Prefix"))
	if prefix == "" {
		prefix = route.prefix()
	}
	upgrade := request.Header.Get("Upgrade")
	proxy := &httputil.ReverseProxy{
		Rewrite: func(proxyRequest *httputil.ProxyRequest) {
			proxyRequest.Out.URL.Scheme = "http"
			proxyRequest.Out.URL.Host = "code-server"
			proxyRequest.Out.URL.Path = route.suffix
			// Preserve the browser-facing authority for code-server's WebSocket
			// Origin check; the custom transport still dials the attempt Unix socket.
			publicHost := strings.TrimSpace(proxyRequest.In.Header.Get("X-Fusion-Public-Host"))
			if publicHost == "" {
				publicHost = proxyRequest.In.Host
			}
			proxyRequest.Out.Host = publicHost
			proxyRequest.Out.Header.Set("X-Forwarded-Prefix", strings.TrimSuffix(prefix, "/"))
			proxyRequest.Out.Header.Del("Authorization")
			proxyRequest.Out.Header.Del("Cookie")
			for name := range proxyRequest.Out.Header {
				if strings.HasPrefix(strings.ToLower(name), "x-fusion-") {
					proxyRequest.Out.Header.Del(name)
				}
			}
		},
		Transport: item.process.Transport(),
		ModifyResponse: func(response *http.Response) error {
			if upgrade != "" && response.StatusCode != http.StatusSwitchingProtocols {
				slog.Warn("code-server WebSocket upgrade rejected", "status", response.StatusCode, "path", route.suffix, "host", request.Host, "origin", request.Header.Get("Origin"))
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, proxyErr error) {
			slog.Warn("code-server proxy failed", "path", route.suffix, "upgrade", upgrade, "error", proxyErr)
			http.Error(w, "IDE upstream unavailable: "+proxyErr.Error(), http.StatusBadGateway)
		},
	}
	proxy.ServeHTTP(writer, request)
}

func (h *Host) serveReadiness(writer http.ResponseWriter, binding runnerv1.SessionBinding) {
	writer.Header().Set("Content-Type", "application/json")
	writer.Header().Set("Cache-Control", "no-store")
	encoded, err := os.ReadFile(h.readinessPath(binding))
	if errors.Is(err, os.ErrNotExist) {
		writer.WriteHeader(http.StatusAccepted)
		_, _ = writer.Write([]byte("{\"schemaVersion\":\"fusion.agent-ide-readiness/v1\",\"status\":\"starting\",\"phase\":\"starting_code_server\"}\n"))
		return
	}
	if err != nil || len(encoded) > 8*1024 || !json.Valid(encoded) {
		http.Error(writer, "invalid IDE readiness state", http.StatusInternalServerError)
		return
	}
	_, _ = writer.Write(append(encoded, '\n'))
}

func (h *Host) Close() error {
	h.cancel()
	h.mu.Lock()
	defer h.mu.Unlock()
	var result error
	for key, item := range h.items {
		result = errors.Join(result, item.process.Stop())
		delete(h.items, key)
	}
	return result
}

func (h *Host) authorized(request *http.Request, route ideRoute) bool {
	expected := h.config.InternalToken
	got := request.Header.Get("X-Fusion-IDE-Token")
	if expected == "" || subtle.ConstantTimeCompare([]byte(got), []byte(expected)) != 1 {
		return false
	}
	return request.Header.Get("X-Fusion-Workspace-ID") == route.workspaceID &&
		request.Header.Get("X-Fusion-Task-ID") == route.taskID &&
		request.Header.Get("X-Fusion-Runtime-Generation") == strconv.Itoa(route.generation) &&
		request.Header.Get("X-Fusion-Stage-ID") == route.workNodeID &&
		request.Header.Get("X-Fusion-Attempt") == strconv.Itoa(route.attempt) &&
		strings.TrimSpace(request.Header.Get("X-Fusion-User-ID")) != "" &&
		strings.TrimSpace(request.Header.Get("X-Fusion-Lease-ID")) != ""
}

func (h *Host) binding(route ideRoute) (runnerv1.SessionBinding, error) {
	encoded, err := os.ReadFile(runnerv1.SessionBindingPath(h.config.BindingRoot, route.taskID, route.workNodeID, route.attempt))
	if err != nil {
		return runnerv1.SessionBinding{}, err
	}
	var binding runnerv1.SessionBinding
	if err := json.Unmarshal(encoded, &binding); err != nil {
		return binding, errors.New("invalid session binding")
	}
	if binding.TaskID != route.taskID || binding.WorkNodeID != route.workNodeID || binding.Attempt != route.attempt || binding.RuntimeGeneration != route.generation || binding.Ownership != "runner" || binding.BindingRevision == 0 {
		return binding, errors.New("session binding does not match the requested attempt")
	}
	if (strings.HasPrefix(binding.AgentRuntime, "codex@") || strings.HasPrefix(binding.AgentRuntime, "claude@")) && (strings.TrimSpace(binding.NativeSessionID) == "" || !filepath.IsAbs(binding.ProviderSocket)) {
		return binding, errors.New("Agent session binding is not attachable")
	}
	if !within(h.config.WorktreeRoot, binding.WorkDir) {
		return binding, errors.New("session worktree is outside the configured root")
	}
	return binding, nil
}

func (h *Host) acquire(_ context.Context, binding runnerv1.SessionBinding) (*instance, error) {
	key := instanceKey(binding)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.reapIdleLocked(time.Now())
	if item := h.items[key]; item != nil {
		item.active++
		item.lastUsed = time.Now()
		return item, nil
	}
	digest := runnerv1.SessionBindingDigest(binding.TaskID, binding.WorkNodeID, binding.Attempt)
	base := filepath.Join(h.config.RuntimeRoot, fmt.Sprintf("g%d-%s", binding.RuntimeGeneration, digest))
	if err := os.MkdirAll(filepath.Join(base, "data"), 0o750); err != nil {
		return nil, err
	}
	settingsDir := filepath.Join(base, "data", "User")
	if err := os.MkdirAll(settingsDir, 0o750); err != nil {
		return nil, err
	}
	settings, _ := json.MarshalIndent(map[string]any{
		"extensions.autoCheckUpdates": false, "extensions.autoUpdate": false,
		"security.workspace.trust.enabled": false, "telemetry.telemetryLevel": "off", "workbench.startupEditor": "none",
		"terminal.integrated.env.linux": map[string]string{"FUSION_PROCESS_ORIGIN": "user"},
	}, "", "  ")
	if err := os.WriteFile(filepath.Join(settingsDir, "settings.json"), settings, 0o640); err != nil {
		return nil, err
	}
	extensionsDir, err := prepareExtensions(h.config.ExtensionsDir, base)
	if err != nil {
		return nil, fmt.Errorf("prepare writable IDE extensions: %w", err)
	}
	bindingPath := runnerv1.SessionBindingPath(h.config.BindingRoot, binding.TaskID, binding.WorkNodeID, binding.Attempt)
	readinessPath := h.readinessPath(binding)
	if err := os.Remove(readinessPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("reset IDE readiness: %w", err)
	}
	process, err := h.config.Launcher.Launch(h.ctx, binding, LaunchConfig{
		SocketPath: filepath.Join(base, "server.sock"), UserDataDir: filepath.Join(base, "data"), ExtensionsDir: extensionsDir,
		Environment: []string{
			"FUSION_SESSION_BINDING=" + bindingPath,
			"ACP_SESSION_BINDING=" + bindingPath,
		},
	})
	if err != nil {
		return nil, err
	}
	item := &instance{process: process, active: 1, lastUsed: time.Now()}
	h.items[key] = item
	go safego.Run("ide.host_watch", func() { h.watch(key, process) })
	return item, nil
}

func (h *Host) readinessPath(binding runnerv1.SessionBinding) string {
	digest := runnerv1.SessionBindingDigest(binding.TaskID, binding.WorkNodeID, binding.Attempt)
	return filepath.Join(h.config.RuntimeRoot, fmt.Sprintf("g%d-%s", binding.RuntimeGeneration, digest), "data", "fusion-session-readiness.json")
}

func (h *Host) release(key string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if item := h.items[key]; item != nil {
		if item.active > 0 {
			item.active--
		}
		item.lastUsed = time.Now()
	}
}

func (h *Host) watch(key string, process Process) {
	select {
	case <-h.ctx.Done():
	case <-process.Done():
	}
	h.mu.Lock()
	if item := h.items[key]; item != nil && item.process == process {
		delete(h.items, key)
	}
	h.mu.Unlock()
}

func (h *Host) reapIdleLocked(now time.Time) {
	for key, item := range h.items {
		if item.active == 0 && now.Sub(item.lastUsed) >= h.config.IdleTTL {
			_ = item.process.Stop()
			delete(h.items, key)
		}
	}
}

type ideRoute struct {
	workspaceID string
	taskID      string
	generation  int
	workNodeID  string
	attempt     int
	suffix      string
}

func (r ideRoute) key() string {
	return r.taskID + "\x00" + strconv.Itoa(r.generation) + "\x00" + r.workNodeID + "\x00" + strconv.Itoa(r.attempt)
}
func (r ideRoute) prefix() string {
	return fmt.Sprintf("/runtime-ide/w/%s/tasks/%s/g/%d/worknodes/%s/attempts/%d/", r.workspaceID, r.taskID, r.generation, r.workNodeID, r.attempt)
}

func parseRoute(raw string) (ideRoute, error) {
	parts := strings.Split(strings.TrimPrefix(raw, "/"), "/")
	if len(parts) < 11 || parts[0] != "runtime-ide" || parts[1] != "w" || parts[3] != "tasks" || parts[5] != "g" || parts[7] != "worknodes" || parts[9] != "attempts" {
		return ideRoute{}, errors.New("invalid IDE route")
	}
	generation, generationErr := strconv.Atoi(parts[6])
	attempt, attemptErr := strconv.Atoi(parts[10])
	if generationErr != nil || attemptErr != nil || generation < 1 || attempt < 1 || parts[2] == "" || parts[4] == "" || parts[8] == "" {
		return ideRoute{}, errors.New("invalid IDE route identity")
	}
	suffix := "/"
	if len(parts) > 11 {
		suffix += strings.Join(parts[11:], "/")
	}
	return ideRoute{workspaceID: parts[2], taskID: parts[4], generation: generation, workNodeID: parts[8], attempt: attempt, suffix: suffix}, nil
}

func instanceKey(binding runnerv1.SessionBinding) string {
	return binding.TaskID + "\x00" + strconv.Itoa(binding.RuntimeGeneration) + "\x00" + binding.WorkNodeID + "\x00" + strconv.Itoa(binding.Attempt)
}

func within(root, candidate string) bool {
	root, rootErr := filepath.EvalSymlinks(root)
	candidate, candidateErr := filepath.EvalSymlinks(candidate)
	if rootErr != nil || candidateErr != nil || !filepath.IsAbs(root) || !filepath.IsAbs(candidate) {
		return false
	}
	relative, err := filepath.Rel(root, candidate)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}
