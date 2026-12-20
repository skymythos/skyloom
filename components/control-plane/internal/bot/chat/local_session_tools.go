package workspaceagent

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/sessiontools"
)

// LocalSessionTools 为本地会话工具签发仅供 Runner 使用的本轮授权探针。
func (w *Worker) LocalSessionTools(ctx context.Context, principal iam.Principal, run native.RunRequest, accepted api.Accept, version int) (native.SessionTools, func(), error) {
	turn, err := w.prepareLocalSessionTurn(ctx, principal, run, accepted, version)
	if err != nil {
		return native.SessionTools{}, nil, err
	}
	names, err := w.localSessionToolNames(ctx, principal, run, accepted, turn, version)
	if err != nil {
		return native.SessionTools{}, nil, err
	}
	authority, err := w.localDispatchAuthority(ctx, principal, run, accepted, names)
	if err != nil {
		return native.SessionTools{}, nil, err
	}
	if authority == nil {
		names = withoutDispatchTools(names)
	}
	return w.openSessionToolsGrant(ctx, principal, run, names, version, authority)
}

func (w *Worker) prepareLocalSessionTurn(ctx context.Context, principal iam.Principal, run native.RunRequest, accepted api.Accept, version int) (Turn, error) {
	if w.config.SessionCapabilities == nil || w.config.Principals == nil {
		return Turn{}, ErrCapabilityUnavailable
	}
	if version != native.SessionToolsVersion && version != native.SessionToolsProjectVersion && version != native.SessionToolsDispatchVersion && version != native.SessionToolsBrowserVersion {
		return Turn{}, ErrInvalid
	}
	var turn Turn
	if err := convertLocal(accepted.Turn, &turn); err != nil {
		return Turn{}, err
	}
	if !validLocalLarkCLITurn(turn, run, principal) || ctx.Err() != nil {
		return Turn{}, ErrForbidden
	}
	if err := w.authorizeLocalLarkCLIPrincipal(ctx, principal, run.WorkspaceID); err != nil {
		return Turn{}, err
	}
	return turn, nil
}

func (w *Worker) localSessionToolNames(ctx context.Context, principal iam.Principal, run native.RunRequest, accepted api.Accept, turn Turn, version int) ([]string, error) {
	skills, err := localCapabilitySkillTools(ctx, turn)
	if err != nil {
		return nil, err
	}
	names := []string{sessiontools.PresentationToolName, NativeAskUserTool}
	if version == native.SessionToolsBrowserVersion {
		names = append(names, native.SessionToolBrowser)
	}
	for _, skill := range skills {
		names = append(names, skill.Definition().ProviderName())
	}
	if version >= native.SessionToolsProjectVersion && !localGroupExecution(ctx, turn) {
		projectNames, projectErr := w.localSessionProjectNames(ctx, principal, run, accepted, turn, version)
		if projectErr != nil {
			return nil, projectErr
		}
		names = append(names, projectNames...)
	}
	return names, nil
}

func (w *Worker) localSessionProjectNames(ctx context.Context, principal iam.Principal, run native.RunRequest, accepted api.Accept, turn Turn, version int) ([]string, error) {
	ctx = iam.WithPrincipal(ctx, principal)
	tools, _, err := w.localProjectTools(ctx, principal, run, turn, accepted.Conversation.ProjectID)
	if err != nil {
		return nil, err
	}
	coordinator := false
	if accepted.Conversation.ProjectID != "" {
		coordinator, err = w.projectCoordinator(ctx, principal, turn)
		if err != nil {
			return nil, err
		}
	}
	names := []string{}
	_, threadPolicyAvailable := w.config.ProjectTools.(interface {
		ProjectToolAllowed(context.Context, string) (bool, error)
	})
	for _, tool := range coordinatorRuntimeTools(tools, coordinator) {
		name := tool.Definition().ProviderName()
		if (native.IsProjectSessionTool(name) || version >= native.SessionToolsDispatchVersion && isLocalDispatchTool(name)) && (threadPolicyAvailable || isLocalProjectMemoryTool(name)) {
			names = append(names, name)
		}
	}
	return names, nil
}

func isLocalProjectMemoryTool(name string) bool {
	return name == native.SessionToolProjectMemoryRecall || name == native.SessionToolProjectMemoryRemember
}

func (w *Worker) openSessionToolsGrant(ctx context.Context, principal iam.Principal, run native.RunRequest, names []string, version int, authority *native.ProjectDispatchAuthority) (native.SessionTools, func(), error) {
	key := localInteractionKey(principal.SubjectID, run)
	gate := &sessionInteractionGate{}
	if _, loaded := w.localInteractions.LoadOrStore(key, gate); loaded {
		return native.SessionTools{}, nil, ErrCapabilityUnavailable
	}
	tools, err := w.sessionAuthorizationTools(ctx, principal, run, names, gate, authority)
	if err != nil {
		w.localInteractions.CompareAndDelete(key, gate)
		return native.SessionTools{}, nil, err
	}
	endpoint, closeEndpoint, err := w.config.SessionCapabilities.Open(ctx, principal, strings.Join([]string{run.ConversationID, run.TurnID, "runner-session-authorization"}, ":"), run.TurnID, run.WorkspaceID, tools)
	if err != nil {
		w.localInteractions.CompareAndDelete(key, gate)
		return native.SessionTools{}, nil, err
	}
	endpoint.Name = native.SessionToolsAuthorizationServerName
	grant := native.SessionTools{Version: version, Tools: names, Authorization: endpoint, Dispatch: authority}
	if !native.ValidSessionTools(&grant) {
		closeEndpoint()
		w.localInteractions.CompareAndDelete(key, gate)
		return native.SessionTools{}, nil, ErrCapabilityUnavailable
	}
	var once sync.Once
	closeGrant := func() {
		once.Do(func() {
			w.localInteractions.CompareAndDelete(key, gate)
			closeEndpoint()
		})
	}
	stop := context.AfterFunc(ctx, closeGrant)
	return grant, func() { stop(); closeGrant() }, nil
}

func (w *Worker) sessionAuthorizationTools(lifetime context.Context, principal iam.Principal, run native.RunRequest, names []string, gate *sessionInteractionGate, authority *native.ProjectDispatchAuthority) ([]agentruntime.RuntimeTool, error) {
	scope := sessionAuthorizationScope{lifetime: lifetime, run: run, subjectID: principal.SubjectID, fingerprint: principalAuthorizationFingerprint(principal), names: names, gate: gate}
	definition := agentruntime.RuntimeToolDefinition{
		Kind: agentruntime.RuntimeToolQuery, Scope: agentruntime.RuntimeToolScopeIdentity, Name: "runner_session_authorize", Version: "v1",
		Description:  "Authorize a Runner session tool for the current Turn.",
		InputSchema:  json.RawMessage(`{"type":"object","required":["toolName"],"properties":{"toolName":{"type":"string","minLength":1},"interactionId":{"type":"string","minLength":1,"maxLength":256},"phase":{"type":"string","enum":["acquire","check","release"]}},"additionalProperties":false}`),
		OutputSchema: json.RawMessage(`{"type":"object","required":["allowed"],"properties":{"allowed":{"const":true}},"additionalProperties":false}`),
		Timeout:      5 * time.Second, MaxOutputBytes: 1024,
	}
	definitions := []agentruntime.RuntimeToolDefinition{definition}
	if authority != nil {
		definitions = append(definitions, runnerDispatchPrepareDefinition())
	}
	return agentruntime.NewRuntimeTools(definitions, agentruntime.RuntimeToolExecutorFunc(func(ctx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		if call.Name == native.SessionDispatchPrepareToolName {
			return w.prepareRunnerDispatchRegistration(ctx, scope, principal, authority, call)
		}
		return w.authorizeRunnerSessionTool(ctx, scope, call)
	}))
}

type sessionAuthorizationScope struct {
	lifetime    context.Context
	run         native.RunRequest
	subjectID   string
	fingerprint [32]byte
	names       []string
	gate        *sessionInteractionGate
}

func (w *Worker) authorizeRunnerSessionTool(ctx context.Context, scope sessionAuthorizationScope, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	input, err := w.parseSessionAuthorization(ctx, scope, call)
	if err != nil {
		return nil, err
	}
	// 撤权只允许释放该调用持有的屏障，不授予读取或执行能力。
	if input.ToolName != NativeAskUserTool || input.Phase != "release" {
		if !w.sessionPrincipalAuthorized(ctx, scope) {
			return nil, ErrForbidden
		}
		if err := w.authorizeLocalProjectTool(ctx, scope, input.ToolName); err != nil {
			return nil, err
		}
	}
	if !authorizeSessionInteraction(scope.gate, input.ToolName, input.InteractionID, input.Phase) {
		return nil, ErrForbidden
	}
	return json.RawMessage(`{"allowed":true}`), nil
}

func (w *Worker) authorizeLocalProjectTool(ctx context.Context, scope sessionAuthorizationScope, name string) error {
	if !native.IsProjectSessionTool(name) && !isLocalDispatchTool(name) {
		return nil
	}
	if !isLocalProjectMemoryTool(name) && !w.localProjectPolicyAllowed(ctx, name) {
		return ErrForbidden
	}
	if name != native.SessionToolProjectThreadReview && name != native.SessionToolProjectThreadDeliveryCapture && name != native.SessionToolProjectThreadDispatchStop {
		return nil
	}
	return w.authorizeProjectWorkspaceMutation(ctx, scope.run.WorkspaceID)
}

func (w *Worker) localProjectPolicyAllowed(ctx context.Context, name string) bool {
	provider, ok := w.config.ProjectTools.(interface {
		ProjectToolAllowed(context.Context, string) (bool, error)
	})
	if !ok {
		return false
	}
	allowed, err := provider.ProjectToolAllowed(ctx, name)
	return err == nil && allowed
}

func (w *Worker) authorizeProjectWorkspaceMutation(ctx context.Context, workspaceID string) error {
	if w.config.ActionModes == nil || w.config.ActionModes.repository == nil {
		return ErrForbidden
	}
	maximum, err := w.config.ActionModes.repository.GetWorkspaceActionMode(ctx, workspaceID)
	if err != nil || !ValidActionMode(maximum.Mode) || maximum.Mode == ActionModeConfirmEach {
		return ErrForbidden
	}
	return nil
}

// ProjectToolAllowed 在本地项目工具执行前复核平台工具策略。
func (a *Application) ProjectToolAllowed(ctx context.Context, name string) (bool, error) {
	return allowedAgentTool(ctx, a.toolPolicy, name)
}

func (w *Worker) parseSessionAuthorization(ctx context.Context, scope sessionAuthorizationScope, call agentruntime.RuntimeToolCall) (native.SessionToolAuthorization, error) {
	var input native.SessionToolAuthorization
	if scope.lifetime.Err() != nil || ctx.Err() != nil || call.WorkspaceID != scope.run.WorkspaceID || call.TurnID != scope.run.TurnID {
		return input, ErrForbidden
	}
	if !w.localInteractionCurrent(scope.subjectID, scope.run, scope.gate) || json.Unmarshal(call.Arguments, &input) != nil || !slices.Contains(scope.names, input.ToolName) {
		return input, ErrForbidden
	}
	return input, nil
}

func (w *Worker) sessionPrincipalAuthorized(ctx context.Context, scope sessionAuthorizationScope) bool {
	current, err := w.config.Principals.ResolveActivePrincipal(ctx, scope.subjectID)
	return err == nil && principalAuthorizationFingerprint(current) == scope.fingerprint && current.CanAccessWorkspace(scope.run.WorkspaceID)
}

func authorizeSessionInteraction(gate *sessionInteractionGate, name, id, phase string) bool {
	if name != NativeAskUserTool {
		return id == "" && phase == "" && !gate.blocked()
	}
	if id == "" {
		return false
	}
	owner := "runner:" + id
	switch phase {
	case "acquire":
		return gate.acquire(owner, true)
	case "check":
		return gate.check(owner)
	case "release":
		return gate.release(owner)
	default:
		return false
	}
}

func remoteSessionTools(grant *native.SessionTools, available []agentruntime.RuntimeTool) ([]agentruntime.RuntimeTool, error) {
	if grant == nil {
		return available, nil
	}
	if !native.ValidSessionTools(grant) {
		return nil, ErrInvalid
	}
	seen := make(map[string]bool, len(grant.Tools))
	for _, name := range grant.Tools {
		// 浏览器只在 Runner 本地执行，没有云端同名工具可供剔除。
		if seen[name] || name != native.SessionToolBrowser && !containsSessionTool(available, name) {
			return nil, ErrInvalid
		}
		seen[name] = true
	}
	result := make([]agentruntime.RuntimeTool, 0, len(available))
	for _, tool := range available {
		if !seen[tool.Definition().ProviderName()] {
			result = append(result, tool)
		}
	}
	return result, nil
}

func containsSessionTool(tools []agentruntime.RuntimeTool, name string) bool {
	for _, tool := range tools {
		if tool.Definition().ProviderName() == name {
			return true
		}
	}
	return false
}

// 交互工具使用独立端点，避免延长普通平台工具超时；空目录不创建端点。
func (w *Worker) openLocalCapabilityEndpoints(ctx context.Context, principal iam.Principal, run native.RunRequest, question, platform []agentruntime.RuntimeToolDefinition, executor agentruntime.RuntimeToolExecutor) ([]native.MCPServer, []func(), error) {
	var servers []native.MCPServer
	var closes []func()
	if len(question) > 0 {
		// 平台操作确认和 Runner 本地问答分别使用远端与本地端点，名称需隔离以避免 ACP 判重。
		endpoint, closeEndpoint, err := w.openLocalCapabilityEndpoint(ctx, principal, run, "question", "skymythos-platform-interaction", question, executor)
		if err != nil {
			return nil, nil, err
		}
		servers, closes = append(servers, endpoint), append(closes, closeEndpoint)
	}
	if len(platform) > 0 {
		endpoint, closeEndpoint, err := w.openLocalCapabilityEndpoint(ctx, principal, run, "platform", "skymythos-platform", platform, executor)
		if err != nil {
			for _, closeEndpoint := range closes {
				closeEndpoint()
			}
			return nil, nil, err
		}
		servers = append([]native.MCPServer{endpoint}, servers...)
		closes = append(closes, closeEndpoint)
	}
	return servers, closes, nil
}

func (w *Worker) openLocalCapabilityEndpoint(ctx context.Context, principal iam.Principal, run native.RunRequest, scope, name string, definitions []agentruntime.RuntimeToolDefinition, executor agentruntime.RuntimeToolExecutor) (native.MCPServer, func(), error) {
	tools, err := agentruntime.NewRuntimeTools(definitions, executor)
	if err != nil {
		return native.MCPServer{}, nil, err
	}
	endpoint, closeEndpoint, err := w.config.SessionCapabilities.Open(ctx, principal, strings.Join([]string{run.ConversationID, run.TurnID, scope}, ":"), run.TurnID, run.WorkspaceID, tools)
	if err != nil {
		return native.MCPServer{}, nil, err
	}
	endpoint.Name = name
	return endpoint, closeEndpoint, nil
}
