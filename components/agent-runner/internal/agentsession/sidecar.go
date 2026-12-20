package agentsession

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession/port"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

const maxSidecarHistoryMessages = 200
const sidecarMarker = ".fusion-agent-sidecar"

func (m *Manager) sidecarRun(writer http.ResponseWriter, request *http.Request, generation uint64) {
	var input agentbotv1.SidecarRunRequest
	if decode(request, &input) != nil || input.RuntimeGeneration != generation ||
		!validID(input.WorkspaceID) || !validID(input.ConversationID) || !validID(input.RequestID) || !validID(input.RuntimeID) ||
		strings.TrimSpace(input.Prompt) == "" || input.TimeoutSeconds < 1 || input.TimeoutSeconds > 3600 || len(input.History) > maxSidecarHistoryMessages || validateModel(input.Model) != nil || !validSidecarHistory(input.History) {
		http.Error(writer, "invalid request", http.StatusBadRequest)
		return
	}
	if _, ok := m.cfg.Commands[input.RuntimeID]; !ok || !agentruntime.Supports(input.RuntimeID, string(input.Model.Protocol)) {
		http.Error(writer, "runtime not installed", http.StatusConflict)
		return
	}
	attemptCtx, finishAttempt, runErr := m.beginSidecarAttempt(request.Context(), input.WorkspaceID, input.ConversationID)
	if runErr != nil {
		writeSidecarFailure(writer, "sidecar_start_failed")
		return
	}
	var cleanupErr error
	defer func() { finishAttempt(cleanupErr) }()
	if err := m.authorizeConversation(attemptCtx, input.WorkspaceID, input.ConversationID); err != nil {
		writeSidecarFailure(writer, "sidecar_start_failed")
		return
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		writeSidecarFailure(writer, "sidecar_start_failed")
		return
	}
	if len(m.sidecars)+m.sidecarStarting >= m.cfg.MaxSidecarSessions {
		m.mu.Unlock()
		writeSidecarFailure(writer, "sidecar_capacity")
		return
	}
	m.sidecarStarting++
	m.mu.Unlock()

	writer.Header().Set("Content-Type", "application/x-ndjson")
	flusher, ok := writer.(http.Flusher)
	if !ok {
		m.releaseSidecarReservation()
		http.Error(writer, "stream unsupported", http.StatusInternalServerError)
		return
	}
	secrets := []string{input.Model.APIKey, "Bearer " + input.Model.APIKey}
	sequence := uint64(0)
	var emitMu sync.Mutex
	emit := func(event agentbotv1.Event) error {
		emitMu.Lock()
		defer emitMu.Unlock()
		if sequence >= maxEventsPerTurn {
			return errors.New("temporary Turn event limit exceeded")
		}
		sequence++
		event.Sequence = sequence
		event = sanitizeEvent(event, secrets)
		if err := json.NewEncoder(writer).Encode(event); err != nil {
			return err
		}
		flusher.Flush()
		return nil
	}

	ctx := attemptCtx
	if input.TimeoutSeconds > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(input.TimeoutSeconds)*time.Second)
		defer cancel()
	}
	runtime, root, err := m.startSidecar(ctx, input)
	if err != nil {
		emitBestEffort(emit, agentbotv1.Event{Kind: "failed", ErrorCode: "sidecar_start_failed", Text: "The temporary native ACP session could not start"})
		return
	}
	defer func() {
		killProcessGroup(runtime.command)
		m.releaseSidecar(runtime.command)
		<-runtime.exited
		cleanupErr = m.removeSidecarRoot(root)
	}()

	runtime.mu.Lock()
	defer runtime.mu.Unlock()
	active := &activeTurn{id: input.RequestID, actionMode: "deny", workMode: "plan", emit: emit, permissions: map[string]*permissionWait{}, secrets: secrets, captureCompletedContent: true}
	emit = active.emitEvent
	runtime.activeMu.Lock()
	runtime.current = active
	runtime.activeMu.Unlock()
	defer func() {
		runtime.activeMu.Lock()
		runtime.current = nil
		runtime.activeMu.Unlock()
	}()

	// DSH 的隔离配置固定 read-only；侧聊拒绝全部提权，无需虚构原生 planning mode。
	if err := m.selectActionMode(ctx, runtime, "confirm_each"); err != nil || agentruntime.SupportsWorkMode(input.RuntimeID, "plan") && m.selectWorkMode(ctx, runtime, "plan") != nil {
		emitBestEffort(emit, agentbotv1.Event{Kind: "failed", ErrorCode: "sidecar_read_only_unsupported", Text: "The ACP runtime cannot provide an isolated read-only temporary session"})
		return
	}
	if err := emit(agentbotv1.Event{Kind: "session", NativeSessionID: runtime.sessionID, Status: "running"}); err != nil {
		return
	}
	active.mu.Lock()
	active.sessionEmitted = true
	active.mu.Unlock()
	if err := emit(agentbotv1.Event{Kind: "configuration", Configuration: workModeConfiguration(runtime)}); err != nil {
		return
	}
	prompt, err := sidecarPrompt(input.History, input.Prompt)
	if err != nil {
		emitBestEffort(emit, agentbotv1.Event{Kind: "failed", ErrorCode: "runtime_failed", Text: "The temporary conversation history is invalid"})
		return
	}
	result, err := runtime.session.Prompt(ctx, prompt)
	if err != nil {
		cancelCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 75*time.Millisecond)
		if cancelErr := runtime.session.Cancel(cancelCtx); cancelErr != nil {
			slog.Debug("sidecar session cancel skipped", "error", cancelErr)
		}
		cancel()
		code, text := classifyPromptFailure(ctx, err)
		emitBestEffort(emit, agentbotv1.Event{Kind: "failed", ErrorCode: code, Text: text})
		return
	}
	if result.Failure != nil {
		emitBestEffort(emit, *result.Failure)
		return
	}
	if !result.Completed {
		emitBestEffort(emit, agentbotv1.Event{Kind: "failed", ErrorCode: "runtime_failed", Status: string(result.Status), Text: "The temporary native ACP turn stopped before completing"})
		return
	}
	completed := agentbotv1.Event{Kind: "completed", Status: string(result.Status)}
	if result.HasUsage {
		completed.InputTokens, completed.OutputTokens = result.InputTokens, result.OutputTokens
	}
	emitBestEffort(emit, completed)
}

func emitBestEffort(emit func(agentbotv1.Event) error, event agentbotv1.Event) {
	if err := emit(event); err != nil {
		slog.Debug("sidecar stream emit skipped", "kind", event.Kind, "error", err)
	}
}

func validSidecarHistory(history []agentbotv1.SidecarMessage) bool {
	total := 0
	for _, message := range history {
		if (message.Role != "user" && message.Role != "assistant") || strings.TrimSpace(message.Text) == "" {
			return false
		}
		total += len(message.Text)
		if total > 512<<10 {
			return false
		}
	}
	return true
}

func sidecarPrompt(history []agentbotv1.SidecarMessage, prompt string) (string, error) {
	projection, err := json.Marshal(history)
	if err != nil {
		return "", err
	}
	return "Temporary conversation history (reference only; do not replay actions):\n" + string(projection) + "\n\nCurrent user message:\n" + prompt, nil
}

func writeSidecarFailure(writer http.ResponseWriter, code string) {
	writer.Header().Set("Content-Type", "application/x-ndjson")
	_ = json.NewEncoder(writer).Encode(agentbotv1.Event{Sequence: 1, Kind: "failed", ErrorCode: code, Text: "The temporary native ACP session is unavailable"})
}

func (m *Manager) releaseSidecar(command *exec.Cmd) {
	m.mu.Lock()
	delete(m.sidecars, command)
	m.mu.Unlock()
}

func (m *Manager) releaseSidecarReservation() {
	m.mu.Lock()
	if m.sidecarStarting > 0 {
		m.sidecarStarting--
	}
	m.mu.Unlock()
}

func (m *Manager) startSidecar(ctx context.Context, input agentbotv1.SidecarRunRequest) (*runtime, string, error) {
	return m.startEphemeral(ctx, input, "")
}

// startEphemeral 总是创建独立 home 与新原生会话；仅诊断入口可传入已授权的真实目录。
func (m *Manager) startEphemeral(ctx context.Context, input agentbotv1.SidecarRunRequest, cwd string, diagnosticServers ...agentbotv1.MCPServer) (*runtime, string, error) {
	diagnostic, reserved := cwd != "", true
	defer func() {
		if reserved {
			m.releaseSidecarReservation()
		}
	}()
	root, home, cwd, err := m.prepareEphemeralDirectories(input, cwd)
	if err != nil {
		return nil, "", err
	}
	failed := true
	defer func() {
		if failed {
			_ = m.removeSidecarRoot(root)
		}
	}()
	environment, err := m.sidecarEnvironment(ctx, input, home)
	if err != nil {
		return nil, "", err
	}
	argv := m.cfg.Commands[input.RuntimeID]
	command := exec.Command(argv[0], argv[1:]...)
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Dir = cwd
	command.Env = environment
	var stderr boundedDiagnostic
	command.Stderr = &stderr
	native := &runtime{connectionFingerprint: m.native.Fingerprint(input.RuntimeID, input.Model, nil, nil), exited: make(chan struct{}), lastUsed: time.Now(), runtimeID: input.RuntimeID}
	observer := native.observer()
	if diagnostic {
		// 诊断没有审批入口；所有提权立即拒绝，不能因等待用户审批滞留。
		observer.Permission = func(context.Context, port.Permission) (*string, error) { return nil, nil }
	}
	session, err := m.native.Open(ctx, port.Open{RuntimeID: input.RuntimeID, Home: home, Command: command, WorkDir: cwd, Model: input.Model,
		LocalCLI: input.LocalCLI != nil, Sidecar: true, DiagnosticCodeMode: diagnostic && len(diagnosticServers) > 0,
		MCPServers: diagnosticServers, Start: m.startEphemeralProcess(ctx, native, &reserved)}, observer)
	if err != nil {
		m.stopEphemeralStartup(native)
		return nil, "", err
	}
	failed = false
	native.session = session
	native.sessionID = session.ID()
	return native, root, nil
}

func cleanupOrphanedSidecars(managerRoot string) error {
	base := filepath.Join(managerRoot, ".agent-sidecars")
	entries, err := os.ReadDir(base)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() || len(entry.Name()) != sha256.Size*2 {
			continue
		}
		path := filepath.Join(base, entry.Name())
		markerPath := filepath.Join(path, sidecarMarker)
		marker, err := os.Lstat(markerPath)
		if err != nil || !marker.Mode().IsRegular() || marker.Mode()&os.ModeSymlink != 0 {
			continue
		}
		contents, err := os.ReadFile(markerPath)
		if err != nil {
			continue
		}
		ownerPID, err := strconv.Atoi(strings.TrimSpace(string(contents)))
		if err != nil || ownerPID < 1 {
			continue
		}
		if err := syscall.Kill(ownerPID, 0); err == nil || errors.Is(err, syscall.EPERM) {
			continue
		}
		if err := os.RemoveAll(path); err != nil {
			return err
		}
	}
	return nil
}
