package managed

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	taskruntime "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/runtime"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/model"
	sandboxprovider "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir"
	contentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/chatcontent"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

const managedWorkNodeID = "managed-role"

type managedRuntimeFactory func(context.Context, sandboxprovider.Sandbox, model.Resolved, func(taskruntime.ManagedEvent)) (taskruntime.ManagedRuntime, error)

type managedExecutionState struct {
	ExecutionID string                   `json:"executionId"`
	WorkspaceID string                   `json:"workspaceId"`
	State       managedrole.State        `json:"state"`
	Text        string                   `json:"text,omitempty"`
	ErrorCode   string                   `json:"errorCode,omitempty"`
	Content     []contentv1.Part         `json:"content,omitempty"`
	UIArtifacts []managedrole.UIArtifact `json:"uiArtifacts,omitempty"`
}

func (s managedExecutionState) execution() managedrole.Execution {
	return managedrole.Execution{
		ExecutionID: s.ExecutionID,
		State:       s.State,
		Text:        s.Text,
		ErrorCode:   s.ErrorCode,
		Content:     chatcontent.Clone(s.Content),
		UIArtifacts: s.UIArtifacts,
	}
}

type supervisorManagedEngine struct {
	mu                 sync.Mutex
	active             map[string]bool
	states             map[string]managedExecutionState
	cancels            map[string]context.CancelFunc
	shutdowns          map[string]<-chan struct{}
	runtimeFactory     managedRuntimeFactory
	httpClient         *http.Client
	newMCPProxyCommand func(context.Context) *exec.Cmd
	ownerID            string
	workspaceRoot      string
}

// NewSupervisorManagedEngine 在授权工作目录内直接执行单节点托管角色生命周期，不依赖 Supervisor 或 DAG 调度。
func NewSupervisorManagedEngine(ownerID, workspaceRoot string, factory managedRuntimeFactory) *supervisorManagedEngine {
	httpClient := safehttp.New(45 * time.Second)
	httpClient.CheckRedirect = func(*http.Request, []*http.Request) error {
		return errors.New("skill download redirects are forbidden")
	}
	return &supervisorManagedEngine{
		ownerID:            ownerID,
		workspaceRoot:      filepath.Clean(workspaceRoot),
		active:             map[string]bool{},
		states:             map[string]managedExecutionState{},
		cancels:            map[string]context.CancelFunc{},
		shutdowns:          map[string]<-chan struct{}{},
		runtimeFactory:     factory,
		httpClient:         httpClient,
		newMCPProxyCommand: defaultMCPProxyCommand,
	}
}

// Close cancels active direct managed executions and waits for runtime and proxy cleanup.
func (e *supervisorManagedEngine) Close() {
	cancels, shutdowns := e.drainActiveHandles()
	for _, cancel := range cancels {
		cancel()
	}
	for _, shutdown := range shutdowns {
		<-shutdown
	}
}

func (e *supervisorManagedEngine) drainActiveHandles() ([]context.CancelFunc, []<-chan struct{}) {
	e.mu.Lock()
	defer e.mu.Unlock()
	cancels := make([]context.CancelFunc, 0, len(e.cancels))
	for _, cancel := range e.cancels {
		cancels = append(cancels, cancel)
	}
	shutdowns := make([]<-chan struct{}, 0, len(e.shutdowns))
	for _, shutdown := range e.shutdowns {
		shutdowns = append(shutdowns, shutdown)
	}
	e.cancels = map[string]context.CancelFunc{}
	e.shutdowns = map[string]<-chan struct{}{}
	return cancels, shutdowns
}

func (e *supervisorManagedEngine) Active() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.active) > 0
}

func (e *supervisorManagedEngine) Start(ctx context.Context, request managedrole.StartRequest, workspace string) (managedrole.Execution, error) {
	if len(request.Capabilities.LocalMCP) != 0 || len(request.Capabilities.ConnectorBindings) != 0 {
		return managedrole.Execution{}, errors.New("managed Role Agent supports only connector-free Remote MCP")
	}
	executionID := managedExecutionID(request.InvocationID)
	if existing, ok := e.activeExecution(executionID); ok {
		return existing, nil
	}
	if _, err := sandboxprovider.NewExistingDirectory(workspace); err != nil {
		return managedrole.Execution{}, err
	}
	runtimeRoot := managedRuntimeRoot(workspace, executionID)
	if existing, found, err := readManagedState(runtimeRoot, executionID); err != nil {
		return managedrole.Execution{}, err
	} else if found {
		return existing.execution(), nil
	}
	return e.startNewExecution(ctx, request, workspace, runtimeRoot, executionID)
}

func (e *supervisorManagedEngine) activeExecution(executionID string) (managedrole.Execution, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.active[executionID] {
		return managedrole.Execution{}, false
	}
	return e.states[executionID].execution(), true
}

func (e *supervisorManagedEngine) startNewExecution(ctx context.Context, request managedrole.StartRequest, workspace, runtimeRoot, executionID string) (managedrole.Execution, error) {
	attemptDir, outputDir, err := prepareManagedExecutionDirs(runtimeRoot)
	if err != nil {
		return managedrole.Execution{}, err
	}
	if err = e.materializeSkills(ctx, runtimeRoot, request); err != nil {
		return managedrole.Execution{}, err
	}
	initial := managedExecutionState{ExecutionID: executionID, WorkspaceID: request.WorkspaceID, State: managedrole.StateWorking}
	if err = writeManagedState(runtimeRoot, initial); err != nil {
		return managedrole.Execution{}, err
	}
	executionContext, cancel := context.WithCancel(context.WithoutCancel(ctx))
	if e.runtimeFactory == nil {
		shutdown := e.registerExecution(executionID, initial, cancel)
		e.launchDeterministicExecution(executionContext, runtimeRoot, initial, shutdown)
		return initial.execution(), nil
	}
	return e.startRuntimeExecution(executionContext, cancel, request, workspace, runtimeRoot, attemptDir, outputDir, initial)
}

func (e *supervisorManagedEngine) startRuntimeExecution(execCtx context.Context, cancel context.CancelFunc, request managedrole.StartRequest, workspace, runtimeRoot, attemptDir, outputDir string, initial managedExecutionState) (managedrole.Execution, error) {
	addresses, waitProxies, err := e.startMCPProxies(execCtx, request)
	if err != nil {
		cancel()
		waitProxies()
		return managedrole.Execution{}, err
	}
	payload, err := managedArtifactPayload(request, addresses)
	if err != nil {
		cancel()
		waitProxies()
		return managedrole.Execution{}, err
	}
	resolved := managedResolvedModel(request)
	stageReq, err := managedStageRequest(initial.ExecutionID, workspace, runtimeRoot, attemptDir, outputDir, request, addresses, resolved)
	if err != nil {
		cancel()
		waitProxies()
		return managedrole.Execution{}, err
	}
	sandbox := sandboxprovider.Sandbox{TaskID: initial.ExecutionID, RootDir: workspace, TaskDir: workspace, RuntimeDir: runtimeRoot, WorkDir: workspace}
	var eventsMu sync.Mutex
	var events []taskruntime.ManagedEvent
	runtime, err := e.runtimeFactory(artifactruntime.WithPayload(execCtx, payload), sandbox, resolved, func(event taskruntime.ManagedEvent) {
		eventsMu.Lock()
		events = append(events, event)
		eventsMu.Unlock()
	})
	if err != nil {
		cancel()
		waitProxies()
		return managedrole.Execution{}, err
	}
	shutdown := e.registerExecution(initial.ExecutionID, initial, cancel)
	go e.runManagedRuntime(execCtx, cancel, waitProxies, runtime, stageReq, runtimeRoot, initial, &eventsMu, &events, shutdown)
	return initial.execution(), nil
}

func (e *supervisorManagedEngine) registerExecution(id string, initial managedExecutionState, cancel context.CancelFunc) chan struct{} {
	shutdown := make(chan struct{})
	e.mu.Lock()
	e.active[id] = true
	e.states[id] = initial
	e.cancels[id] = cancel
	e.shutdowns[id] = shutdown
	e.mu.Unlock()
	return shutdown
}

func (e *supervisorManagedEngine) launchDeterministicExecution(execCtx context.Context, runtimeRoot string, initial managedExecutionState, shutdown chan struct{}) {
	go func() {
		defer close(shutdown)
		final := initial
		if execCtx.Err() != nil {
			final.State, final.ErrorCode = managedrole.StateFailed, "managed_execution_failed"
		} else {
			final.State, final.Text = managedrole.StateCompleted, "托管角色执行已完成。"
			final.Content = chatcontent.FromResult(final.Text, nil)
		}
		_ = writeManagedState(runtimeRoot, final)
		e.finishExecution(initial.ExecutionID, final)
	}()
}

func (e *supervisorManagedEngine) runManagedRuntime(execCtx context.Context, cancel context.CancelFunc, waitProxies func(), runtime taskruntime.ManagedRuntime, stageReq taskruntime.ManagedStageRequest, runtimeRoot string, initial managedExecutionState, eventsMu *sync.Mutex, events *[]taskruntime.ManagedEvent, shutdown chan struct{}) {
	defer close(shutdown)
	runErr := runtime.ExecuteManaged(execCtx, stageReq)
	ctxErr := execCtx.Err()
	_ = runtime.Close()
	cancel()
	waitProxies()
	final := buildTerminalManagedState(initial, stageReq.AttemptDir, runErr, ctxErr, eventsMu, events)
	_ = writeManagedState(runtimeRoot, final)
	e.finishExecution(initial.ExecutionID, final)
}

func buildTerminalManagedState(initial managedExecutionState, attemptDir string, runErr, ctxErr error, eventsMu *sync.Mutex, events *[]taskruntime.ManagedEvent) managedExecutionState {
	if runErr != nil || ctxErr != nil {
		initial.State, initial.ErrorCode = managedrole.StateFailed, "managed_execution_failed"
		return initial
	}
	eventsMu.Lock()
	snapshot := managedFinalSnapshot(*events)
	eventsMu.Unlock()
	content, err := managedSnapshotContent(snapshot)
	if err == nil && snapshot != nil {
		initial.State = managedrole.StateCompleted
		initial.Content = content
		initial.Text = strings.TrimSpace(chatcontent.Text(content))
		return initial
	}
	initial.State = managedrole.StateCompleted
	initial.Text = readAttemptResultText(attemptDir)
	initial.Content = chatcontent.FromResult(initial.Text, nil)
	return initial
}

func readAttemptResultText(attemptDir string) string {
	root, err := os.OpenRoot(attemptDir)
	if err != nil {
		return "托管角色执行已完成。"
	}
	defer func() { _ = root.Close() }()
	raw, err := root.ReadFile("result.md")
	if err != nil {
		return "托管角色执行已完成。"
	}
	if trimmed := strings.TrimSpace(string(raw)); trimmed != "" {
		return trimmed
	}
	return "托管角色执行已完成。"
}

func (e *supervisorManagedEngine) finishExecution(id string, final managedExecutionState) {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.active, id)
	delete(e.cancels, id)
	delete(e.shutdowns, id)
	e.states[id] = final
}

func (e *supervisorManagedEngine) Get(_ context.Context, request managedrole.GetRequest) (managedrole.Execution, error) {
	if state, ok := e.cachedState(request); ok {
		return state.execution(), nil
	}
	workspace := filepath.Join(e.workspaceRoot, "sessions", request.WorkspaceID, request.ConversationID)
	runtimeRoot := managedRuntimeRoot(workspace, request.ExecutionID)
	state, found, err := readManagedState(runtimeRoot, request.ExecutionID)
	if err != nil {
		return managedrole.Execution{}, err
	}
	if !found || (state.WorkspaceID != "" && state.WorkspaceID != request.WorkspaceID) {
		return managedrole.Execution{}, os.ErrNotExist
	}
	return state.execution(), nil
}

func (e *supervisorManagedEngine) cachedState(request managedrole.GetRequest) (managedExecutionState, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	state, ok := e.states[request.ExecutionID]
	if !ok || (state.WorkspaceID != "" && state.WorkspaceID != request.WorkspaceID) {
		return managedExecutionState{}, false
	}
	return state, true
}

func (e *supervisorManagedEngine) Cancel(ctx context.Context, request managedrole.GetRequest) error {
	exec, err := e.Get(ctx, request)
	if err != nil {
		return err
	}
	if exec.State != managedrole.StateWorking && exec.State != managedrole.StateInputRequired {
		return nil
	}
	e.mu.Lock()
	cancel := e.cancels[request.ExecutionID]
	shutdown := e.shutdowns[request.ExecutionID]
	e.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if shutdown != nil {
		<-shutdown
	}
	return nil
}

func managedExecutionID(invocationID string) string {
	return managedrole.ExecutionID(invocationID)
}

func managedRuntimeRoot(workspace, executionID string) string {
	return filepath.Join(workspace, ".fusion", "managed-executions", executionID)
}

func prepareManagedExecutionDirs(runtimeRoot string) (string, string, error) {
	attemptDir := filepath.Join(runtimeRoot, "worknodes", managedWorkNodeID, "attempts", "1")
	outputDir := filepath.Join(attemptDir, "outputs")
	if err := os.MkdirAll(outputDir, 0o700); err != nil {
		return "", "", err
	}
	return attemptDir, outputDir, nil
}

func readManagedState(runtimeRoot, executionID string) (managedExecutionState, bool, error) {
	root, err := os.OpenRoot(runtimeRoot)
	if errors.Is(err, os.ErrNotExist) {
		return managedExecutionState{}, false, nil
	}
	if err != nil {
		return managedExecutionState{}, false, err
	}
	defer func() { _ = root.Close() }()
	raw, err := root.ReadFile("state.json")
	if errors.Is(err, os.ErrNotExist) {
		return managedExecutionState{}, false, nil
	}
	if err != nil {
		return managedExecutionState{}, false, err
	}
	var state managedExecutionState
	if err := json.Unmarshal(raw, &state); err != nil {
		return managedExecutionState{}, false, err
	}
	if state.ExecutionID == "" {
		state.ExecutionID = executionID
	}
	return state, true, nil
}

func writeManagedState(runtimeRoot string, state managedExecutionState) error {
	if err := os.MkdirAll(runtimeRoot, 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(runtimeRoot, ".state-")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if err = tmp.Chmod(0o600); err == nil {
		_, err = tmp.Write(raw)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(name, filepath.Join(runtimeRoot, "state.json"))
}

func managedResolvedModel(request managedrole.StartRequest) model.Resolved {
	return model.Resolved{
		GatewayID:          request.Model.GatewayID,
		GatewayRevision:    request.Model.GatewayRevision,
		CredentialRevision: request.Model.CredentialRevision,
		Model:              request.Model.ModelID,
		ProviderID:         request.Model.ProviderID,
		ModelID:            request.Model.ModelID,
		Protocol:           request.Model.Protocol,
		BaseURL:            request.Model.BaseURL,
		Secret:             request.Model.APIKey,
	}
}

func managedStageRequest(executionID, workspace, runtimeRoot, attemptDir, outputDir string, request managedrole.StartRequest, addresses map[string]string, resolved model.Resolved) (taskruntime.ManagedStageRequest, error) {
	runtimeID := "codex"
	if runnerv1.ModelProtocol(request.Model.Protocol) == runnerv1.ModelProtocolAnthropicMessages {
		runtimeID = "claude"
	}
	descriptor, ok := agentruntime.Lookup(runtimeID)
	if !ok {
		return taskruntime.ManagedStageRequest{}, errors.New("managed ACP runtime unavailable")
	}
	stage := taskruntime.ManagedStageRequest{
		ExecutionID:     executionID,
		WorkNodeID:      managedWorkNodeID,
		Title:           "Managed Role",
		Prompt:          buildManagedRolePrompt(request),
		Outputs:         []string{"managed-role-result.md"},
		RuntimeID:       runtimeID,
		AdapterVersion:  descriptor.AdapterVersion,
		AgentVersion:    descriptor.AgentVersion,
		ProtocolVersion: descriptor.ACPProtocolVersion,
		Model:           resolved,
		WorkDir:         workspace,
		RuntimeDir:      runtimeRoot,
		AttemptDir:      attemptDir,
		OutputDir:       outputDir,
	}
	for _, skill := range request.Capabilities.Skills {
		stage.Skills = append(stage.Skills, taskruntime.ManagedVersionRef{Name: skill.SkillName, Version: skill.Version})
	}
	for _, server := range request.Capabilities.StdioMCP {
		stage.MCPServers = append(stage.MCPServers, taskruntime.ManagedMCPServer{Name: server.ServerName, Version: server.Version, Transport: "stdio", Command: server.Command, Args: append([]string(nil), server.Args...), EnvKeys: append([]string(nil), server.EnvKeys...)})
	}
	for _, server := range request.Capabilities.RemoteMCP {
		stage.MCPServers = append(stage.MCPServers, taskruntime.ManagedMCPServer{Name: server.ServerName, Version: server.Version, Transport: server.Transport, Address: addresses[server.ID]})
	}
	return stage, nil
}

func buildManagedRolePrompt(request managedrole.StartRequest) string {
	prompt := strings.TrimSpace(request.RolePrompt) + memberInstructionContext(request.InstructionContext) + "\n\n## 当前任务\n" + strings.TrimSpace(request.Instruction)
	if memory := strings.TrimSpace(request.MemoryText()); memory != "" {
		prompt += "\n\n## 会话记忆\n" + memory
	}
	return prompt
}

// ProductionManagedRuntimeFactory 将原生 ACP 配置绑定到受管执行所需的运行时工厂。
func ProductionManagedRuntimeFactory(config taskruntime.ACPConfig) managedRuntimeFactory {
	return func(ctx context.Context, sandbox sandboxprovider.Sandbox, resolved model.Resolved, emit func(taskruntime.ManagedEvent)) (taskruntime.ManagedRuntime, error) {
		return taskruntime.StartManagedACP(ctx, sandbox, resolved, config, emit)
	}
}
