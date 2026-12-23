package acpdriver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	nativecore "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness"
	harness "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness/acp"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/cliaccess"
	agentdriver "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/driver"
	dagrun "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/model"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/processgroup"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/sessiongateway"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/smartapproval"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	acp "github.com/coder/acp-go-sdk"
)

const ProtocolVersion uint32 = 1

const stageContextEnvironment = "FUSION_STAGE_CONTEXT_FILE"

type Adapter = nativecore.Adapter

type Config struct {
	NativeCommands map[string]string
	TaskCLI        *cliaccess.Client
	Secrets        []string

	// ValidateExecution 在每个 WorkNode 启动前复验执行端身份；失败不启动 CLI。
	ValidateExecution func(context.Context) error
	Adapters          map[string]Adapter
	Model             model.Resolved
	Environment       []string
	Emit              func(dagrun.Event)
	CaptureContent    bool
	PlatformSystem    string
	SessionGateway    *sessiongateway.Manager

	AgentBridge           string
	ArtifactConfiguration artifactruntime.Payload
	WorkNodeHomes         map[string]string
	WorkNodeModels        map[string]model.Resolved
}

type Driver struct {
	config        Config
	reviewer      *smartapproval.Reviewer
	mu            sync.RWMutex
	contentMu     sync.Mutex
	content       map[taskContentKey]*taskContent
	sessions      map[string]*activeSession
	cliSecrets    []string
	usageSequence atomic.Uint64
}

type activeSession struct {
	baseMCP            []acp.McpServer
	cwd                string
	capabilities       acp.AgentCapabilities
	replaying          *atomic.Bool
	mcpFingerprint     string
	runtimeID          string
	composerCache      composerConfigurationCache
	configMu           sync.Mutex
	memberMu           sync.Mutex
	memberCancel       context.CancelFunc
	closing            atomic.Bool
	currentModel       dagrun.ModelSelection
	updateRequest      func(dagrun.StageRequest)
	interruptQuestions func()
	client             *acp.ClientSideConnection
	id                 string
	queued             chan sessionMessage
	initial            dagrun.ModelSelection
	configuration      acp.NewSessionResponse
	attempt            int
	lastModelCallID    string
	turns              *turnGate
}

type sessionMessage struct {
	text  string
	model *dagrun.ModelSelection
}

func New(config Config) (*Driver, error) {
	if len(config.Adapters) == 0 {
		return nil, errors.New("ACP adapter registry is required")
	}
	for id, adapter := range config.Adapters {
		if id == "" || adapter.RuntimeID != id || adapter.Version == "" || len(adapter.Command) == 0 || strings.TrimSpace(adapter.Command[0]) == "" {
			return nil, fmt.Errorf("invalid ACP adapter registration %q", id)
		}
	}
	config.Model = config.Model.Clone()
	stageModels := make(map[string]model.Resolved, len(config.WorkNodeModels))
	for id, resolved := range config.WorkNodeModels {
		stageModels[id] = resolved.Clone()
	}
	config.WorkNodeModels = stageModels
	return &Driver{config: config, reviewer: smartapproval.NewReviewerFromEnv(), sessions: make(map[string]*activeSession), cliSecrets: append([]string(nil), config.Secrets...)}, nil
}

func (d *Driver) Execute(ctx context.Context, request dagrun.StageRequest) error {
	prep, err := prepareStageExecution(ctx, d, request)
	if err != nil {
		return err
	}
	request, adapter, environment := prep.request, prep.adapter, prep.environment
	retainProvider := request.Continuation != nil
	attach, err := d.ownerAccess().Attach(ctx, runnerv1.SessionBinding{TaskID: request.TaskID, WorkNodeID: request.Stage.ID, Attempt: request.Attempt, AgentRuntime: adapter.RuntimeID, WorkDir: request.WorkDir}, request.Continuation != nil, environment)
	if err != nil {
		return err
	}
	providerSocket, terminalSocket := attach.ProviderSocket, attach.TerminalSocket
	environment = attach.Environment
	if providerSocket != "" {
		defer func() {
			if !retainProvider {
				d.config.SessionGateway.CloseProvider(request.TaskID, request.Stage.ID, request.Attempt)
			}
		}()
	}
	command := exec.CommandContext(ctx, adapter.Command[0], adapter.Command[1:]...)
	processgroup.ConfigureCancellation(command)
	command.Dir = request.WorkDir
	command.Env = append(os.Environ(), environment...)
	stdin, err := command.StdinPipe()
	if err != nil {
		return fmt.Errorf("open ACP stdin: %w", err)
	}
	stdout, err := command.StdoutPipe()
	if err != nil {
		return fmt.Errorf("open ACP stdout: %w", err)
	}
	var stderr bytes.Buffer
	command.Stderr = &limitedWriter{writer: &stderr, remaining: 64 << 10}
	err = command.Start()
	if err != nil {
		return fmt.Errorf("start %s ACP adapter: %w", adapter.RuntimeID, err)
	}
	attach.TerminalSocket = terminalSocket
	return completeStartedStageExecution(ctx, prep, attach, &retainProvider, command, stdin, stdout, &stderr)
}

// Continue 加载当前 WorkNode Attempt 的原生会话并执行一轮普通聊天。
// 调用者监督生命周期；此方法不运行 DAG，也不修改已冻结的 WorkNode 结果。
func (d *Driver) Continue(ctx context.Context, request dagrun.StageRequest, expectedSessionID, message string) error {
	if d.config.SessionGateway == nil || strings.TrimSpace(message) == "" {
		return agentdriver.ErrSessionContinuationUnavailable
	}
	binding, ok := d.config.SessionGateway.Binding(request.TaskID, request.Stage.ID, request.Attempt)
	if !ok || binding.RuntimeGeneration != request.RuntimeGeneration || binding.NativeSessionID == "" || binding.TurnStatus != "closed" || (expectedSessionID != "" && expectedSessionID != binding.NativeSessionID) {
		return agentdriver.ErrSessionContinuationUnavailable
	}
	if _, err := os.Stat(binding.WorkDir); err != nil {
		return fmt.Errorf("%w: WorkNode directory: %v", agentdriver.ErrSessionContinuationUnavailable, err)
	}
	request.WorkDir = binding.WorkDir
	currentModel := request.Model.Clone()
	request.Continuation = &dagrun.SessionContinuation{NativeSessionID: binding.NativeSessionID, Message: message, Model: &currentModel}
	return d.Execute(ctx, request)
}

func (d *Driver) environmentForWorkNode(runtimeID, workNodeID string) []string {
	environment := harness.TaskEnvironment(runtimeID, d.workNodeModel(workNodeID).Native(), d.config.NativeCommands, d.config.Environment)
	if home, ok := d.config.WorkNodeHomes[workNodeID]; ok {
		environment = replaceEnvironment(environment, "HOME", home)
		environment = replaceEnvironment(environment, "CODEX_HOME", filepath.Join(home, ".codex"))
		environment = replaceEnvironment(environment, "CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
		environment = replaceEnvironment(environment, "PI_CODING_AGENT_DIR", filepath.Join(home, ".pi", "agent"))
		environment = replaceEnvironment(environment, "QWEN_HOME", filepath.Join(home, ".qwen"))
	}
	return environment
}

func (d *Driver) workNodeModel(workNodeID string) model.Resolved {
	if resolved, exists := d.config.WorkNodeModels[workNodeID]; exists {
		return resolved
	}
	return d.config.Model
}

type mcpRuntimeConfiguration struct {
	gateway bool
	URL     string            `json:"url,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Command string            `json:"command,omitempty"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
}

type mcpArtifactConfiguration struct {
	MCPServers map[string]mcpRuntimeConfiguration `json:"mcpServers"`
}

func (d *Driver) mcpServers(stage dagrun.Stage) ([]acp.McpServer, error) {
	configured := map[string]mcpRuntimeConfiguration{}
	for _, value := range d.config.ArtifactConfiguration.Configurations {
		if value.Binding.Kind != "mcp" {
			continue
		}
		var artifact mcpArtifactConfiguration
		decoder := json.NewDecoder(bytes.NewReader(value.Content))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&artifact) != nil || len(artifact.MCPServers) == 0 {
			return nil, errors.New("invalid MCP runtime configuration")
		}
		for name, runtime := range artifact.MCPServers {
			if name == "" {
				return nil, errors.New("Workflow MCP configuration requires a server name")
			}
			if _, duplicate := configured[name]; duplicate {
				return nil, fmt.Errorf("duplicate MCP runtime configuration %q", name)
			}
			runtime.gateway = value.MCPGateway
			configured[name] = runtime
		}
	}
	result := make([]acp.McpServer, 0, len(stage.MCPServers))
	for _, server := range stage.MCPServers {
		runtime := configured[server.Name]
		if server.Transport == "stdio" {
			if runtime.gateway {
				return nil, errors.New("gateway MCP cannot use stdio")
			}
			stdio, err := workflowStdioMCP(server, runtime)
			if err != nil {
				return nil, err
			}
			result = append(result, stdio)
			continue
		}
		if runtime.Command != "" || len(runtime.Args) > 0 || len(runtime.Env) > 0 {
			return nil, errors.New("remote MCP cannot execute a command")
		}
		// Gateway 凭据由 sidecar 持有；模型只使用已冻结的代理地址。
		if runtime.gateway {
			runtime.Headers = nil
		} else if runtime.URL != "" && runtime.URL != server.Address {
			return nil, fmt.Errorf("MCP %q configuration cannot replace its frozen address", server.Name)
		}
		switch server.Transport {
		case "http", "streamable-http":
			result = append(result, acp.McpServer{Http: &acp.McpServerHttpInline{Name: server.Name, Type: "http", Url: server.Address, Headers: acpHeaders(runtime.Headers)}})
		case "sse":
			result = append(result, acp.McpServer{Sse: &acp.McpServerSseInline{Name: server.Name, Type: "sse", Url: server.Address, Headers: acpHeaders(runtime.Headers)}})
		default:
			return nil, fmt.Errorf("MCP %q uses unsupported ACP transport %q", server.Name, server.Transport)
		}
	}
	return result, nil
}

func (d *Driver) prompt(ctx context.Context, client *acp.ClientSideConnection, sessionID, text string) (string, error) {
	result, err := client.Prompt(ctx, acp.PromptRequest{SessionId: acp.SessionId(sessionID), Prompt: []acp.ContentBlock{acp.TextBlock(text)}})
	if err != nil {
		return "", err
	}
	if failure := harness.PromptSessionFailure(result.Meta); failure != nil && failure.Phase == "active" {
		category := strings.TrimSpace(failure.Category)
		if category == "" {
			category = "provider_error"
		}
		message := strings.TrimSpace(failure.SafeMessage)
		if message == "" {
			message = "Agent provider reported a session failure"
		}
		return "", fmt.Errorf("ACP session failed (%s): %s", category, message)
	}
	switch result.StopReason {
	case acp.StopReasonEndTurn, acp.StopReasonCancelled:
		return string(result.StopReason), nil
	default:
		return "", fmt.Errorf("ACP prompt stopped with %q", result.StopReason)
	}
}

func (d *Driver) promptTurn(ctx context.Context, client *acp.ClientSideConnection, turns *turnGate, sessionID string, request dagrun.StageRequest, adapter Adapter, text string, platformContent []string) (string, error) {
	d.startTaskContent(request, sessionID)
	base := dagrun.Event{TaskID: request.TaskID, SchemaVersion: 1, WorkNodeID: request.Stage.ID, Attempt: request.Attempt, SessionID: sessionID, Runtime: adapter.RuntimeID + "@" + adapter.Version, AgentName: agentName(adapter.RuntimeID), Data: eventData(map[string]any{"kind": "turn", "model": request.Model, "messageId": request.SessionMessageID}), ProviderID: request.Model.ProviderID, ModelID: request.Model.ModelID}
	started := base
	started.Type = "session.turn.started"
	d.emit(started)
	if d.config.CaptureContent {
		for index, body := range platformContent {
			if body == "" {
				continue
			}
			d.emit(observationContentEvent(base, "system", "platform_system", "text", fmt.Sprintf("platform-system-%d", index+1), body))
		}
		d.emit(observationContentEvent(base, "prompt", "user_prompt", "text", "", composerUserText(request, text)))
	}
	turns.begin()
	stopReason, err := d.prompt(ctx, client, sessionID, text)
	turns.end()
	finished := base
	if err != nil {
		finished.Type = "session.turn.failed"
		finished.Summary = err.Error()
	} else {
		finished.Type = "session.turn.completed"
	}
	d.emit(finished)
	return stopReason, err
}

func (d *Driver) Queue(ctx context.Context, taskID, workNodeID, message string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	message = strings.TrimSpace(message)
	if message == "" {
		return errors.New("ACP queued message must not be empty")
	}
	d.mu.RLock()
	session := d.sessions[sessionKey(taskID, workNodeID)]
	d.mu.RUnlock()
	if session == nil {
		return agentdriver.ErrSessionNotRunning
	}
	select {
	case session.queued <- sessionMessage{text: message}:
		if d.config.SessionGateway != nil {
			_ = d.config.SessionGateway.UpdateStatus(taskID, workNodeID, session.attempt, "followup_queued")
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (d *Driver) Intervene(ctx context.Context, taskID, workNodeID, message string) error {
	d.mu.RLock()
	session := d.sessions[sessionKey(taskID, workNodeID)]
	d.mu.RUnlock()
	if session == nil {
		return agentdriver.ErrSessionNotRunning
	}
	if d.config.SessionGateway != nil {
		_ = d.config.SessionGateway.UpdateStatus(taskID, workNodeID, session.attempt, "interrupting")
	}
	if session.interruptQuestions != nil {
		session.interruptQuestions()
	}
	if err := session.cancelTurn(ctx); err != nil {
		return err
	}
	return d.Queue(ctx, taskID, workNodeID, message)
}

// Stop interrupts the active native turn without cancelling the Stage
// execution context or starting a replacement turn. Follow-up and intervene
// remain separate command-inbox intents at the Runner boundary.
func (d *Driver) Stop(ctx context.Context, taskID, workNodeID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	d.mu.RLock()
	session := d.sessions[sessionKey(taskID, workNodeID)]
	d.mu.RUnlock()
	if session == nil {
		return agentdriver.ErrSessionNotRunning
	}
	if d.config.SessionGateway != nil {
		_ = d.config.SessionGateway.UpdateStatus(taskID, workNodeID, session.attempt, "interrupting")
	}
	if session.interruptQuestions != nil {
		session.interruptQuestions()
	}
	return session.cancelTurn(ctx)
}

// cancelTurn cancels the active native turn. A cancel that races the start of
// a turn is sent after the prompt request, because the agent ignores it before.
func (session *activeSession) cancelTurn(ctx context.Context) error {
	if session.turns != nil && !session.turns.requestStop() {
		return nil
	}
	return session.client.Cancel(ctx, acp.CancelNotification{SessionId: acp.SessionId(session.id)})
}

func (d *Driver) environment(runtimeID string) []string {
	return harness.TaskEnvironment(runtimeID, d.config.Model.Native(), d.config.NativeCommands, d.config.Environment)
}

func (d *Driver) rememberModelCallID(sessionID, modelCallID string) {
	if sessionID == "" || modelCallID == "" {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if session := d.sessions[sessionID]; session != nil {
		session.lastModelCallID = modelCallID
	}
}

func (d *Driver) sessionLastModelCallID(sessionID string) string {
	d.mu.RLock()
	defer d.mu.RUnlock()
	if session := d.sessions[sessionID]; session != nil {
		return session.lastModelCallID
	}
	return ""
}

func (d *Driver) handleUpdate(request dagrun.StageRequest, adapter Adapter, notification acp.SessionNotification) {
	base, ok := buildUpdateEvent(d, request, adapter, notification)
	if !ok {
		return
	}
	base = d.sanitizeCLIEvent(base)
	d.contentMu.Lock()
	defer d.contentMu.Unlock()
	message := d.composeTaskContent(request, &base)
	if base.Message != "" || base.Type != "session.assistant_message" {
		d.emit(base)
		if d.config.SessionGateway != nil {
			_ = d.config.SessionGateway.Publish(request.TaskID, request.Stage.ID, request.Attempt, base.Type, base)
		}
	}
	if message == nil {
		return
	}
	d.emit(*message)
	if d.config.SessionGateway != nil {
		_ = d.config.SessionGateway.Publish(request.TaskID, request.Stage.ID, request.Attempt, message.Type, *message)
	}
}

func (d *Driver) emit(event dagrun.Event) {
	if d.config.Emit != nil {
		d.config.Emit(event)
	}
}

func (d *Driver) processError(adapter Adapter, err error, stderr string) error {
	stderr = strings.TrimSpace(d.SanitizeDiagnosticLog(stderr))
	if stderr != "" {
		return fmt.Errorf("%s ACP: %w (%s)", adapter.RuntimeID, err, stderr)
	}
	return fmt.Errorf("%s ACP: %w", adapter.RuntimeID, err)
}

func (d *Driver) registerActiveSession(request dagrun.StageRequest, sessionID string, active *activeSession) func() {
	key := sessionKey(request.TaskID, request.Stage.ID)
	d.mu.Lock()
	d.sessions[key] = active
	d.mu.Unlock()
	return func() {
		d.mu.Lock()
		delete(d.sessions, key)
		d.mu.Unlock()
		d.forgetTaskContent(request, sessionID)
	}
}

var _ agentdriver.Driver = (*Driver)(nil)
