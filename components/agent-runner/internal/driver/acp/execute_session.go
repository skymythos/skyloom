package acpdriver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	agentdriver "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/driver"
	dagrun "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
	harness "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness/acp"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/model"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/sessiongateway"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
	acp "github.com/coder/acp-go-sdk"
)

type preparedStageExecution struct {
	driver          *Driver
	request         dagrun.StageRequest
	adapter         Adapter
	resolved        model.Resolved
	environment     []string
	platformContent []string
}

func prepareStageExecution(ctx context.Context, d *Driver, request dagrun.StageRequest) (preparedStageExecution, error) {
	adapter, resolved, request, err := validateStageRequestAndModel(ctx, d, request)
	if err != nil {
		return preparedStageExecution{}, err
	}
	stageContextPath, err := prepareStageContextFile(request)
	if err != nil {
		return preparedStageExecution{}, err
	}
	platformContent, err := collectPlatformContent(d, stageContextPath)
	if err != nil {
		return preparedStageExecution{}, err
	}
	environment, err := buildStageExecutionEnvironment(ctx, d, request, adapter, resolved, stageContextPath)
	if err != nil {
		return preparedStageExecution{}, err
	}
	return preparedStageExecution{driver: d, request: request, adapter: adapter, resolved: resolved, environment: environment, platformContent: platformContent}, nil
}

func validateStageRequestAndModel(ctx context.Context, d *Driver, request dagrun.StageRequest) (Adapter, model.Resolved, dagrun.StageRequest, error) {
	if d.config.ValidateExecution != nil {
		if err := d.config.ValidateExecution(ctx); err != nil {
			return Adapter{}, model.Resolved{}, request, fmt.Errorf("execution capabilities changed: %w", err)
		}
	}
	adapter, resolved, err := validateStageRuntime(d, request)
	if err != nil {
		return Adapter{}, model.Resolved{}, request, err
	}
	if err := enforceModelLock(continuationLockRequest(request, resolved), resolved); err != nil {
		return Adapter{}, model.Resolved{}, request, err
	}
	if request.Continuation != nil && request.Continuation.Model != nil {
		request.Model = request.Continuation.Model.Clone()
	}
	return adapter, resolved, request, nil
}

func validateStageRuntime(d *Driver, request dagrun.StageRequest) (Adapter, model.Resolved, error) {
	lock := request.Stage.AgentRuntime
	resolved := d.workNodeModel(request.Stage.ID)
	adapter, exists := d.config.Adapters[lock.RuntimeID]
	if !exists || adapter.Version != lock.AdapterVersion || lock.ProtocolVersion != ProtocolVersion {
		return Adapter{}, model.Resolved{}, fmt.Errorf("stage %q Agent Runtime lock is not installed", request.Stage.ID)
	}
	protocol := effectiveProtocol(request.Model.Protocol, request.Model.ProviderID)
	if d.config.Model.Source != executionmanifest.ModelSourceLocalCLI && !agentruntime.Supports(lock.RuntimeID, protocol) {
		return Adapter{}, model.Resolved{}, fmt.Errorf("stage %q Agent Runtime %q does not support model protocol %q", request.Stage.ID, lock.RuntimeID, protocol)
	}
	return adapter, resolved, nil
}

func continuationLockRequest(request dagrun.StageRequest, resolved model.Resolved) dagrun.StageRequest {
	if request.Continuation == nil || request.Model.Source == executionmanifest.ModelSourceLocalCLI {
		return request
	}
	// 已授权的前一轮可能切过兼容模型；仍按持久事件校验网关、凭据和协议，
	// 仅用本进程冻结的初始模型核对原执行锁。
	request.Model.Profile = resolved.Model
	request.Model.ModelID = resolved.ModelID
	request.Model.ContextWindowTokens = resolved.ContextWindowTokens
	request.Model.MaxOutputTokens = resolved.MaxOutputTokens
	request.Model.InputModalities = slices.Clone(resolved.InputModalities)
	return request
}

func prepareStageContextFile(request dagrun.StageRequest) (string, error) {
	if request.Continuation == nil {
		return materializeStageContext(request)
	}
	stageContextPath := filepath.Join(request.AttemptDir, ".fusion-stage-context.md")
	if _, err := os.Stat(stageContextPath); err != nil {
		return "", fmt.Errorf("%w: frozen WorkNode context is unavailable: %w", agentdriver.ErrSessionContinuationUnavailable, err)
	}
	return stageContextPath, nil
}

func collectPlatformContent(d *Driver, stageContextPath string) ([]string, error) {
	if !d.config.CaptureContent {
		return nil, nil
	}
	var platformContent []string
	if system := strings.TrimSpace(d.config.PlatformSystem); system != "" {
		platformContent = append(platformContent, system)
	}
	stageContext, err := readStageContextFile(stageContextPath)
	if err != nil {
		return nil, fmt.Errorf("read materialized Stage context for observability: %w", err)
	}
	if len(stageContext) > 0 {
		platformContent = append(platformContent, string(stageContext))
	}
	return platformContent, nil
}

func readStageContextFile(stageContextPath string) ([]byte, error) {
	root, err := os.OpenRoot(filepath.Dir(stageContextPath))
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	return root.ReadFile(filepath.Base(stageContextPath))
}

func buildStageExecutionEnvironment(ctx context.Context, d *Driver, request dagrun.StageRequest, adapter Adapter, resolved model.Resolved, stageContextPath string) ([]string, error) {
	if d.config.Model.Source == executionmanifest.ModelSourceLocalCLI {
		if err := executionmanifest.ValidateLocalCLIEnvironment(request.Stage.Environment); err != nil {
			return nil, err
		}
	}
	environment, err := resolveStageEnvironment(request.Stage.Environment, os.LookupEnv)
	if err != nil {
		return nil, err
	}
	environment = append(environment, d.environmentForWorkNode(adapter.RuntimeID, request.Stage.ID)...)
	environment, err = d.taskCLIEnvironment(ctx, request, adapter.RuntimeID, environment)
	if err != nil {
		return nil, err
	}
	// These values are injected for this process invocation only. They bind a
	// Skill's Recall/report context to the executing WorkNode; the platform
	// still validates them against the Task bearer at its HTTP boundary.
	environment = append(environment,
		"FUSION_WORK_NODE_ID="+request.Stage.ID,
		"FUSION_WORK_NODE_ATTEMPT="+strconv.Itoa(request.Attempt),
		"SKYMYTHOS_WORK_NODE_ID="+request.Stage.ID,
		"SKYMYTHOS_WORK_NODE_ATTEMPT="+strconv.Itoa(request.Attempt),
		stageContextEnvironment+"="+stageContextPath,
	)
	environment = d.nativeControlEnvironment(adapter.RuntimeID, environment)
	return harness.PrepareGatewayEnvironment(adapter.RuntimeID, "", environment, resolved.Native())
}

type startedAdapterProcess struct {
	stdin       io.WriteCloser
	stderr      *bytes.Buffer
	client      *acp.ClientSideConnection
	initialized acp.InitializeResponse
	wait        func() error
}

func completeStartedStageExecution(ctx context.Context, prep preparedStageExecution, attach ownerAttachment, retainProvider *bool, command *exec.Cmd, stdin io.WriteCloser, stdout io.ReadCloser, stderr *bytes.Buffer) error {
	defer func() { _ = command.Wait() }()
	defer func() { _ = stdin.Close() }()
	d, request, adapter, resolved := prep.driver, prep.request, prep.adapter, prep.resolved
	turns := &turnGate{}
	state := newRunnerCallbackState(d, request, adapter)
	client, initialized, err := harness.Connect(ctx, state.handler, turns.writer(stdin), stdout, harness.ClientProfile{Name: "fusion-runner", Title: "Fusion Runner", Version: "1", GatewayAuthentication: true, SessionFailures: true})
	if err != nil {
		return d.processError(adapter, err, stderr.String())
	}
	proc := &startedAdapterProcess{stdin: stdin, stderr: stderr, client: client, initialized: initialized, wait: command.Wait}
	if proc.initialized.ProtocolVersion != acp.ProtocolVersion(ProtocolVersion) {
		return fmt.Errorf("%s ACP adapter negotiated unsupported protocol %d", adapter.RuntimeID, proc.initialized.ProtocolVersion)
	}
	if err := harness.AuthenticateGateway(ctx, proc.client, adapter.RuntimeID, resolved.Source == executionmanifest.ModelSourceLocalCLI, resolved.BaseURL, resolved.ProviderID, gatewayHeaders(resolved)); err != nil {
		return d.processError(adapter, fmt.Errorf("configure frozen gateway: %w", err), proc.stderr.String())
	}
	return manageLiveACPSession(ctx, prep, attach, retainProvider, proc, state, turns)
}

type runnerCallbackState struct {
	turnMu      sync.RWMutex
	turnRequest dagrun.StageRequest
	liveSession atomic.Value
	replaying   atomic.Bool
	handler     *runnerClient
}

func newRunnerCallbackState(d *Driver, request dagrun.StageRequest, adapter Adapter) *runnerCallbackState {
	state := &runnerCallbackState{turnRequest: request}
	state.liveSession.Store("")
	state.replaying.Store(request.Continuation != nil)
	state.handler = &runnerClient{
		onPermission: func(callCtx context.Context, input acp.RequestPermissionRequest) (acp.RequestPermissionResponse, error) {
			if string(input.SessionId) != state.liveSession.Load().(string) {
				return deniedPermission(), nil
			}
			return d.composerPermission(callCtx, state.current(), input)
		},
		onUpdate: func(_ context.Context, notification acp.SessionNotification) error {
			if state.replaying.Load() || string(notification.SessionId) != state.liveSession.Load().(string) {
				return nil
			}
			d.handleUpdate(state.current(), adapter, notification)
			return nil
		},
	}
	return state
}

func (s *runnerCallbackState) current() dagrun.StageRequest {
	s.turnMu.RLock()
	defer s.turnMu.RUnlock()
	return s.turnRequest
}

func (s *runnerCallbackState) update(request dagrun.StageRequest) {
	s.turnMu.Lock()
	s.turnRequest = request
	s.turnMu.Unlock()
}

func manageLiveACPSession(ctx context.Context, prep preparedStageExecution, attach ownerAttachment, retainProvider *bool, proc *startedAdapterProcess, state *runnerCallbackState, turns *turnGate) error {
	d, request, adapter := prep.driver, prep.request, prep.adapter
	servers, interruptQuestions, questionUnavailable, cleanupQuestions, err := configureStageMCP(ctx, d, request, proc.initialized)
	if err != nil {
		return err
	}
	if cleanupQuestions != nil {
		defer cleanupQuestions()
	}
	created, err := openOrRestoreACPSession(ctx, proc.client, proc.initialized, request, adapter, servers, &state.replaying, d, proc.stderr)
	if err != nil {
		return err
	}
	cleanupBinding, err := registerSessionGatewayBinding(d, request, adapter, created, attach, retainProvider)
	if err != nil {
		return err
	}
	if cleanupBinding != nil {
		defer cleanupBinding()
	}
	if err := enforceSessionModelForSource(ctx, proc.client, created, request.Model, adapter.RuntimeID); err != nil {
		return d.processError(adapter, err, proc.stderr.String())
	}
	sessionID := string(created.SessionId)
	state.liveSession.Store(sessionID)
	active := &activeSession{baseMCP: servers, cwd: request.WorkDir, capabilities: proc.initialized.AgentCapabilities, replaying: &state.replaying, runtimeID: adapter.RuntimeID, currentModel: request.Model.Clone(), updateRequest: state.update, interruptQuestions: interruptQuestions, client: proc.client, id: sessionID, queued: make(chan sessionMessage, 32), attempt: request.Attempt, initial: request.Model.Clone(), configuration: created, turns: turns}
	turns.setCancel(func() {
		_ = proc.client.Cancel(context.WithoutCancel(ctx), acp.CancelNotification{SessionId: created.SessionId})
	})
	cleanupSession := d.registerActiveSession(request, sessionID, active)
	defer cleanupSession()
	emitSessionStartEvents(d, request, adapter, created, sessionID, questionUnavailable)
	return runSessionPromptLoop(ctx, d, proc.client, turns, active, state, request, adapter, prep.platformContent, proc.stderr)
}

func registerSessionGatewayBinding(d *Driver, request dagrun.StageRequest, adapter Adapter, created acp.NewSessionResponse, attach ownerAttachment, retainProvider *bool) (func(), error) {
	if d.config.SessionGateway == nil {
		return nil, nil
	}
	if request.Continuation != nil {
		return func() {
			_ = d.config.SessionGateway.UpdateStatus(request.TaskID, request.Stage.ID, request.Attempt, "closed")
		}, nil
	}
	if _, err := d.config.SessionGateway.Open(sessiongateway.Binding{
		TaskID: request.TaskID, WorkNodeID: request.Stage.ID, Attempt: request.Attempt,
		RuntimeGeneration: request.RuntimeGeneration, WorkDir: request.WorkDir,
		AgentRuntime: adapter.RuntimeID + "@" + adapter.Version,
		ACPSessionID: string(created.SessionId), NativeSessionID: string(created.SessionId), ProviderSocket: attach.ProviderSocket, TerminalSocket: attach.TerminalSocket,
	}); err != nil {
		return nil, fmt.Errorf("open ACP session binding: %w", err)
	}
	*retainProvider = true
	_ = d.config.SessionGateway.UpdateStatus(request.TaskID, request.Stage.ID, request.Attempt, "running")
	return func() {
		_ = d.config.SessionGateway.CloseBinding(request.TaskID, request.Stage.ID, request.Attempt, "closed")
	}, nil
}

func configureStageMCP(ctx context.Context, d *Driver, request dagrun.StageRequest, initialized acp.InitializeResponse) ([]acp.McpServer, func(), bool, func(), error) {
	servers, err := d.mcpServers(request.Stage)
	if err != nil {
		return nil, nil, false, nil, err
	}
	var interruptQuestions func()
	var cleanup func()
	if request.AskQuestion != nil && initialized.AgentCapabilities.McpCapabilities.Http {
		questions, err := startWorkflowQuestions(ctx, request.AskQuestion)
		if err != nil {
			return nil, nil, false, nil, err
		}
		cleanup = questions.Close
		interruptQuestions = questions.Interrupt
		for _, server := range servers {
			if server.Http != nil && server.Http.Name == "skymythos_user_question" {
				questions.Close()
				return nil, nil, false, nil, errors.New("reserved Workflow question MCP name")
			}
		}
		servers = append(servers, questions.Server)
	}
	questionUnavailable := request.AskQuestion != nil && !initialized.AgentCapabilities.McpCapabilities.Http
	return servers, interruptQuestions, questionUnavailable, cleanup, nil
}

func openOrRestoreACPSession(ctx context.Context, client *acp.ClientSideConnection, initialized acp.InitializeResponse, request dagrun.StageRequest, adapter Adapter, servers []acp.McpServer, replaying *atomic.Bool, d *Driver, stderr *bytes.Buffer) (acp.NewSessionResponse, error) {
	var created acp.NewSessionResponse
	if request.Continuation != nil {
		if !harness.CanResumeACP(initialized.AgentCapabilities) {
			return created, agentdriver.ErrSessionContinuationUnavailable
		}
		loaded, loadErr := harness.RestoreACP(ctx, client, initialized.AgentCapabilities, request.Continuation.NativeSessionID, request.WorkDir, servers)
		if loadErr != nil {
			return created, fmt.Errorf("%w: restore ACP session: %w", agentdriver.ErrSessionContinuationUnavailable, loadErr)
		}
		replaying.Store(false)
		created = acp.NewSessionResponse{SessionId: acp.SessionId(request.Continuation.NativeSessionID), ConfigOptions: loaded.ConfigOptions, Modes: loaded.Modes}
	} else {
		var err error
		created, err = client.NewSession(ctx, acp.NewSessionRequest{Cwd: request.WorkDir, McpServers: servers})
		if err != nil {
			return created, d.processError(adapter, err, stderr.String())
		}
	}
	if created.SessionId == "" {
		return created, errors.New("ACP adapter returned an empty session ID")
	}
	return created, nil
}

func emitSessionStartEvents(d *Driver, request dagrun.StageRequest, adapter Adapter, created acp.NewSessionResponse, sessionID string, questionUnavailable bool) {
	d.emit(dagrun.Event{TaskID: request.TaskID, Type: "session.started", SchemaVersion: 1, WorkNodeID: request.Stage.ID, Attempt: request.Attempt, SessionID: sessionID, Runtime: adapter.RuntimeID + "@" + adapter.Version, AgentName: agentName(adapter.RuntimeID), Message: agentName(adapter.RuntimeID) + " ACP Session 已启动", Data: eventData(map[string]any{"kind": "session", "model": request.Model, "modelSwitchSupported": request.Model.Source != "local_cli" && supportsModelSelection(created), "modelOptions": offeredModelIDs(created, adapter.RuntimeID), "configuration": harness.PublicConfiguration(adapter.RuntimeID, created.ConfigOptions, created.Modes)})})
	if questionUnavailable {
		d.emit(dagrun.Event{TaskID: request.TaskID, WorkNodeID: request.Stage.ID, Attempt: request.Attempt, SessionID: sessionID, Type: "session.capability.unavailable", SchemaVersion: 1, Runtime: adapter.RuntimeID + "@" + adapter.Version, Message: "当前 Agent 适配器未声明 HTTP MCP 能力，结构化用户提问不可用。", Data: eventData(map[string]any{"capability": "user_question", "reason": "http_mcp_unavailable"})})
	}
}

func runSessionPromptLoop(ctx context.Context, d *Driver, client *acp.ClientSideConnection, turns *turnGate, active *activeSession, state *runnerCallbackState, request dagrun.StageRequest, adapter Adapter, platformContent []string, stderr *bytes.Buffer) error {
	prompt, err := initialTurnPrompt(ctx, d, active, request)
	if err != nil {
		return err
	}
	stopReason, err := d.promptTurn(ctx, client, turns, active.id, request, adapter, prompt, platformContent)
	if err != nil {
		return d.processError(adapter, err, stderr.String())
	}
	for {
		message, done, err := nextFollowupMessage(ctx, d, active, request, adapter, active.id, stopReason)
		if err != nil || done {
			return err
		}
		if d.config.SessionGateway != nil {
			_ = d.config.SessionGateway.UpdateStatus(request.TaskID, request.Stage.ID, request.Attempt, "running")
		}
		request, err = applyQueuedModel(ctx, d, client, active, state, request, adapter, message.model, stderr)
		if err != nil {
			return err
		}
		stopReason, err = d.promptTurn(ctx, client, turns, active.id, request, adapter, message.text, nil)
		if err != nil {
			return d.processError(adapter, err, stderr.String())
		}
	}
}

func initialTurnPrompt(ctx context.Context, d *Driver, active *activeSession, request dagrun.StageRequest) (string, error) {
	prompt := stagePrompt(request)
	if request.Continuation != nil {
		prompt = request.Continuation.Message
	}
	if d.config.Model.Source == executionmanifest.ModelSourceLocalCLI && request.Continuation == nil {
		prompt = d.config.PlatformSystem + "\n\n" + prompt
	}
	if request.Model.Composer == nil {
		return prompt, nil
	}
	return d.prepareComposerPrompt(ctx, active, request, prompt)
}

func nextFollowupMessage(ctx context.Context, d *Driver, active *activeSession, request dagrun.StageRequest, adapter Adapter, sessionID, stopReason string) (sessionMessage, bool, error) {
	if stopReason == "cancelled" {
		if d.config.SessionGateway != nil {
			_ = d.config.SessionGateway.UpdateStatus(request.TaskID, request.Stage.ID, request.Attempt, "waiting_followup")
		}
		select {
		case message := <-active.queued:
			return message, false, nil
		case <-ctx.Done():
			return sessionMessage{}, true, ctx.Err()
		}
	}
	d.mu.Lock()
	select {
	case message := <-active.queued:
		d.mu.Unlock()
		return message, false, nil
	default:
		active.closing.Store(true)
		d.mu.Unlock()
		d.emit(dagrun.Event{TaskID: request.TaskID, Type: "session.completed", SchemaVersion: 1, WorkNodeID: request.Stage.ID, Attempt: request.Attempt, SessionID: sessionID, Runtime: adapter.RuntimeID + "@" + adapter.Version, AgentName: agentName(adapter.RuntimeID), Message: agentName(adapter.RuntimeID) + " ACP Session 已完成", Data: eventData(map[string]any{"kind": "session"})})
		return sessionMessage{}, true, nil
	}
}

func applyQueuedModel(ctx context.Context, d *Driver, client *acp.ClientSideConnection, active *activeSession, state *runnerCallbackState, request dagrun.StageRequest, adapter Adapter, next *dagrun.ModelSelection, stderr *bytes.Buffer) (dagrun.StageRequest, error) {
	if next == nil {
		return request, nil
	}
	// Selection belongs to this queued message, and becomes effective only
	// after the previous Prompt finished. Failed selection never sends text.
	if err := selectSessionModel(ctx, client, active.configuration, agentruntime.ModelValueForRoute(adapter.RuntimeID, next.ModelID, next.Protocol, false), true); err != nil {
		return request, d.processError(adapter, err, stderr.String())
	}
	request.Model = next.Clone()
	state.update(request)
	return request, nil
}
