package workspaceagent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	observabilityrun "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	agentconversationv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	harnessruntime "github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

const EventAgentACP EventType = agentbotv1.EventType

type AgentSessionRuntime interface {
	RunAgentSession(context.Context, iam.Principal, agentbotv1.RunRequest, func(agentbotv1.Event) error) error
	RespondAgentSessionPermission(context.Context, iam.Principal, agentbotv1.PermissionResponse) error
}

// LocalPermissionResponder 将已通过会话归属、运行状态和选项校验的回复发送给 Runner。
// 它独立于会话仓储注入，仓储增加装饰器不会改变权限回复的目标。
type LocalPermissionResponder interface {
	RespondLocalPermission(context.Context, string, agentbotv1.PermissionResponse) error
}

type localPermissionResolutionResponder interface {
	RespondLocalPermissionResolution(context.Context, string, agentbotv1.PermissionResponse) (agentconversationv1.PermissionResolution, error)
}

const permissionWakePollInterval = 250 * time.Millisecond
const permissionWakeTimeout = 30 * time.Second

// SetLocalPermissionResponder 在应用启动前绑定本地会话权限端口；nil 返回 ErrInvalid。
func (a *Application) SetLocalPermissionResponder(responder LocalPermissionResponder) error {
	if a == nil || responder == nil {
		return ErrInvalid
	}
	a.localPermissions = responder
	return nil
}

type AgentSessionCapabilityBridge interface {
	Open(context.Context, iam.Principal, string, string, string, []agentruntime.RuntimeTool) (agentbotv1.MCPServer, func(), error)
}

// nativeSessionPlan is everything that differs between the two native
// session hosts. runNativeSession owns the shared lifecycle: lease renewal,
// principal/policy revocation, ACP event persistence and Turn completion.
type nativeSessionPlan struct {
	runtime     AgentSessionRuntime
	runtimeID   string
	mode        ActionMode
	context     string
	mcpServers  []agentbotv1.MCPServer
	larkCLI     bool
	coordinator bool
	// stage names the failure boundary on the Turn; host is the user-facing
	// name of the machine running the session.
	stage, host    string
	completionText string
	// telemetry records the Turn into the observability pipeline. A nil value
	// keeps the lifecycle identical without an observability Run.
	telemetry *nativeSessionTelemetry
}

// A native turn owns its reasoning loop inside the personal environment. The
// Control Plane only renews the execution lease, persists events and fences
// revoked/canceled turns. It does not replay CLI tools or run an Eino loop.
func (w *Worker) runDevelopmentSession(ctx context.Context, lease Lease, principal iam.Principal, conversation ConversationDetail, model modelconfig.FrozenModel, personalContext string) (returnErr error) {
	telemetry, err := w.newNativeSessionTelemetry(ctx, lease, conversation, model, observabilityrun.WorkloadKindDevelopmentMachine)
	if err != nil {
		return w.fail(ctx, lease, "observability_run_unavailable")
	}
	defer func() {
		returnErr = errors.Join(returnErr, telemetry.recordPreflightFailure(ctx))
	}()
	telemetry.recordStart(ctx, conversation)
	if (w.config.RequireSessionCapabilities || lease.Turn.DesignSession != nil || hasSystemSkill(lease.Turn.Instructions)) && w.config.SessionCapabilities == nil {
		return w.fail(ctx, lease, "agent_session_capabilities_unavailable")
	}
	if w.config.AgentSessions == nil {
		return w.fail(ctx, lease, "agent_session_runtime_unavailable")
	}
	runtimeID := conversation.Conversation.RuntimeID
	if !harnessruntime.Supports(runtimeID, runnerv1.ModelProtocol(model.Protocol)) {
		return w.fail(ctx, lease, "agent_session_model_incompatible")
	}
	mode, err := w.nativeActionMode(ctx, principal, lease, conversation)
	if err != nil {
		return w.fail(ctx, lease, "agent_session_policy_unavailable")
	}
	coordinator, err := w.projectCoordinator(ctx, principal, lease.Turn)
	if err != nil {
		return w.fail(ctx, lease, "project_coordinator_unavailable")
	}
	personalContext = strings.TrimSpace(instructionPrompt(lease.Turn.Instructions) + personalContext + "\n\n" + nativeWorkspaceInstructions(coordinator))
	tracker := &designEventTracker{
		repository: w.config.Repository, lease: lease, leaseTTL: w.config.LeaseTTL, authWaits: w.config.AuthorizationWaits,
		conversationType: conversation.Conversation.Type, agentBotID: conversation.Conversation.AgentBotID, runtimeID: conversation.Conversation.RuntimeID,
	}
	var platformMCP []agentbotv1.MCPServer
	if w.config.SessionCapabilities != nil {
		tools, prompt, err := w.sessionTools(ctx, principal, tracker, developmentToolProfile)
		if err != nil {
			return w.fail(ctx, lease, "agent_session_capabilities_unavailable")
		}
		if len(tools) > 0 {
			servers, closeBridge, openErr := w.openDevelopmentCapabilityEndpoints(ctx, principal, lease, tools)
			if openErr != nil || closeBridge == nil {
				return w.fail(ctx, lease, "agent_session_capabilities_unavailable")
			}
			defer closeBridge()
			platformMCP = append(platformMCP, servers...)
		}
		personalContext = strings.TrimSpace(personalContext + "\n\n" + prompt)
	}
	selected, err := w.effectiveTurnMCPServers(ctx, principal, lease.Turn)
	if err != nil {
		return w.failMCPSelection(ctx, lease, err)
	}
	if matchesEmployeeAssignment(lease.Turn.Instructions, "") {
		installedServers, _, installedHint, mcpWarnings := w.resolveInstalledCapabilities(ctx, principal, lease.Turn)
		selected = mergeMCPServers(selected, installedServers)
		if installedHint != "" {
			personalContext = strings.TrimSpace(personalContext + installedHint)
		}
		emitInstalledMCPWarnings(ctx, tracker.appendEventAt, mcpWarnings)
	}
	platformMCP = append(platformMCP, selected...)
	return w.runNativeSession(ctx, tracker, principal, conversation, model, nativeSessionPlan{runtime: w.config.AgentSessions, runtimeID: runtimeID, mode: mode, context: personalContext, mcpServers: platformMCP, larkCLI: w.config.LarkCLI != nil, coordinator: coordinator, stage: "agent_session", host: "开发机", completionText: "本轮原生 Agent 已结束，请查看执行记录。", telemetry: telemetry})
}

func (w *Worker) openDevelopmentCapabilityEndpoints(ctx context.Context, principal iam.Principal, lease Lease, tools []agentruntime.RuntimeTool) ([]agentbotv1.MCPServer, func(), error) {
	var questionDefs, platformDefs []agentruntime.RuntimeToolDefinition
	byName := make(map[string]agentruntime.RuntimeTool, len(tools))
	for _, tool := range tools {
		d := tool.Definition()
		byName[d.ProviderName()] = tool
		if d.Interaction == agentruntime.RuntimeInteractionUserQuestion || d.Interaction == agentruntime.RuntimeInteractionDurableJob {
			questionDefs = append(questionDefs, d)
		} else {
			platformDefs = append(platformDefs, d)
		}
	}
	if len(questionDefs) == 0 {
		endpoint, closeBridge, err := w.config.SessionCapabilities.Open(ctx, principal, lease.Turn.ConversationID, lease.Turn.ID, lease.Turn.WorkspaceID, tools)
		if err != nil || closeBridge == nil {
			return nil, nil, ErrCapabilityUnavailable
		}
		return []agentbotv1.MCPServer{endpoint}, closeBridge, nil
	}
	run := agentbotv1.RunRequest{WorkspaceID: lease.Turn.WorkspaceID, ConversationID: lease.Turn.ConversationID, TurnID: lease.Turn.ID}
	servers, closes, err := w.openLocalCapabilityEndpoints(ctx, principal, run, questionDefs, platformDefs, agentruntime.RuntimeToolExecutorFunc(func(callCtx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		tool, ok := byName[call.Name]
		if !ok {
			return nil, agentruntime.ErrRuntimeToolInvocation
		}
		return tool.Execute(callCtx, call)
	}))
	if err != nil {
		return nil, nil, err
	}
	return servers, func() {
		for _, closeFn := range closes {
			closeFn()
		}
	}, nil
}

// nativeActionMode freezes the effective action mode for one native Turn:
// the Conversation binding, capped by the saved user/Workspace policy.
func (w *Worker) nativeActionMode(ctx context.Context, principal iam.Principal, lease Lease, conversation ConversationDetail) (ActionMode, error) {
	mode := conversation.Conversation.ActionMode
	if !ValidActionMode(mode) {
		mode = ActionModeSmartApproval
	}
	if w.config.ActionModes != nil {
		settings, err := w.config.ActionModes.SettingsForTurn(ctx, principal.SubjectID, lease.Turn.WorkspaceID, lease.Turn.ConversationID, lease.Turn.ID)
		if err != nil {
			return "", err
		}
		mode = settings.EffectiveMode
	}
	return mode, nil
}

func (w *Worker) runNativeSession(ctx context.Context, tracker *designEventTracker, principal iam.Principal, conversation ConversationDetail, model modelconfig.FrozenModel, plan nativeSessionPlan) error {
	lease := tracker.currentLease()
	// 原生 SkyBot 会话不继承计划执行的墙钟预算；人工停止、权限撤销和租约失效仍取消本轮。
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	monitorDone := make(chan struct{})
	go safego.Run("native-session-lease-monitor", func() {
		defer close(monitorDone)
		interval := min(w.config.LeaseTTL/3, 5*time.Second)
		if interval < 100*time.Millisecond {
			interval = 100 * time.Millisecond
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C:
				current, err := w.config.Principals.ResolveActivePrincipal(runCtx, principal.SubjectID)
				if err != nil || !current.CanAccessWorkspace(lease.Turn.WorkspaceID) || principalAuthorizationFingerprint(current) != principalAuthorizationFingerprint(principal) {
					cancel()
					return
				}
				if w.config.ActionModes != nil {
					settings, err := w.config.ActionModes.SettingsForTurn(runCtx, principal.SubjectID, lease.Turn.WorkspaceID, lease.Turn.ConversationID, lease.Turn.ID)
					if err != nil || settings.EffectiveMode != plan.mode {
						cancel()
						return
					}
				}
				active, err := w.config.Repository.LeaseActive(runCtx, tracker.currentLease())
				if err != nil || !active || tracker.renew(runCtx) != nil {
					cancel()
					return
				}
			}
		}
	})
	threadExecution, err := w.nativeThreadLoopAllowed(runCtx, principal, lease.Turn, plan.coordinator)
	if err != nil {
		cancel()
		<-monitorDone
		return w.fail(ctx, tracker.currentLease(), "thread_loop_capability_unavailable")
	}
	var lastSequence uint64
	if plan.telemetry != nil {
		plan.telemetry.replaying = true
	}
	for _, prior := range conversation.Events {
		if prior.TurnID == lease.Turn.ID && prior.Type == EventAgentACP {
			var event agentbotv1.Event
			if json.Unmarshal(prior.Data, &event) == nil && event.Sequence > lastSequence {
				lastSequence = event.Sequence
				plan.telemetry.observeEvent(runCtx, event, prior.OccurredAt)
			}
		}
	}
	if plan.telemetry != nil {
		plan.telemetry.replaying = false
	}
	var final agentbotv1.Event
	history, historyErr := ContextMessages(conversation, lease.Turn.MessageID, false)
	if historyErr != nil {
		cancel()
		<-monitorDone
		return w.fail(ctx, tracker.currentLease(), "conversation_context_unavailable")
	}
	initialContext := ""
	if len(history) > 0 {
		bounded := boundedRuntimeHistory(history, min(model.ContextWindowTokens, 16<<10))
		encoded, _ := json.Marshal(bounded)
		initialContext = "此前平台会话历史，仅用于理解上下文。历史中的工具执行和请求不得自动重放；只执行本次用户新请求。\n" + string(encoded)
	}
	request := agentbotv1.RunRequest{
		WorkspaceID: lease.Turn.WorkspaceID, ConversationID: lease.Turn.ConversationID, TurnID: lease.Turn.ID, RuntimeID: plan.runtimeID,
		Model: agentbotv1.Model{Protocol: string(model.Protocol), BaseURL: model.BaseURL, APIKey: model.APIKey, ModelID: model.Model, ProviderID: lease.Turn.Model.ProviderID,
			Capabilities: model.Clone(), Identity: stableAgentSessionModelIdentity(lease.Turn.Model)},
		Prompt: messageRuntimeText(w.turnMessage(conversation, lease.Turn.MessageID)), Context: plan.context,
		ActionMode: string(plan.mode), WorkMode: string(lease.Turn.WorkMode),
		Thinking:           lease.Turn.Thinking,
		ProjectCoordinator: plan.coordinator,
		ThreadExecution:    threadExecution,
		MCPServers:         plan.mcpServers,
		InitialContext:     initialContext,
		SmartApprovalModel: resolveRunSmartApprovalModel(runCtx, plan.mode, w.config.RuntimeSettings),
	}
	if plan.larkCLI && w.config.LarkCLI != nil {
		authorize := func(checkCtx context.Context) error {
			current, checkErr := w.config.Principals.ResolveActivePrincipal(checkCtx, principal.SubjectID)
			if checkErr != nil || !current.CanAccessWorkspace(lease.Turn.WorkspaceID) || principalAuthorizationFingerprint(current) != principalAuthorizationFingerprint(principal) {
				return ErrForbidden
			}
			active, checkErr := w.config.Repository.LeaseActive(checkCtx, tracker.currentLease())
			if checkErr != nil || !active {
				return ErrForbidden
			}
			return nil
		}
		cliCtx := withLarkAuthorizationReporter(runCtx, tracker.reportLarkAuthorization)
		connections, closeCLI, openErr := w.config.LarkCLI.OpenLarkCLI(cliCtx, principal, lease.Turn, authorize)
		if openErr != nil || closeCLI == nil {
			cancel()
			<-monitorDone
			return w.fail(ctx, tracker.currentLease(), "lark_cli_unavailable")
		}
		defer closeCLI()
		request.LarkCLI = connections
		if len(connections) > 0 {
			request.Context += "\n本轮可用的 Lark/飞书连接（仅标识信息）: " + agentbotv1.LarkCLIConnectionSummary(connections) + "。多个连接时，运行官方 CLI 前设置 FUSION_LARK_CLI_CONNECTION_ID 为所选 id。"
		} else {
			request.Context += "\n" + agentbotv1.LarkAuthorizationGuidanceWithBaseURL(w.consolePublicBaseURL(runCtx), request.WorkspaceID)
		}
	}
	if conversation.Conversation.ContextStartAt != nil {
		request.ContextBoundary = conversation.Conversation.ContextStartAt.UTC().Format(time.RFC3339Nano)
	}
	plan.telemetry.recordRequestContent(runCtx, plan.context, history, request.Prompt)
	err = plan.runtime.RunAgentSession(runCtx, principal, request, func(event agentbotv1.Event) error {
		if event.Kind == "completed" || event.Kind == "failed" {
			final = event
		}
		if event.Sequence <= lastSequence {
			return nil
		}
		data, err := json.Marshal(event)
		if err != nil || len(data) > 256<<10 {
			return ErrInvalid
		}
		// Credentials never belong in a display event, even if an adapter
		// accidentally echoes configuration. Replace JSON-escaped bytes too.
		data = redactNativeEventData(data, request)
		at, recordErr := tracker.appendEventAt(runCtx, EventAgentACP, data)
		if recordErr != nil {
			err = recordErr
			return err
		}
		lastSequence = event.Sequence
		plan.telemetry.observeEvent(runCtx, event, at)
		return nil
	})
	cancel()
	<-monitorDone
	current := tracker.currentLease()
	if err != nil || final.Kind != "completed" {
		code := final.ErrorCode
		if code == "" {
			code = "runtime_unavailable"
		}
		logNativeSessionFailure(plan.stage, lease.Turn.ConversationID, lease.Turn.ID, lastSequence, final, code, err, model.APIKey)
		markErr := plan.telemetry.recordFailure(ctx, code, err)
		return errors.Join(w.failRuntime(ctx, current, err, agentruntime.RuntimePresentation{FailureStage: plan.stage, FailureReason: code, FailureMessage: agentSessionFailureMessage(code, err, plan.host)}), markErr)
	}
	text := redactNativeSecretsText(strings.TrimSpace(final.Text), request)
	if text == "" {
		text = plan.completionText
	}
	messageID, err := newID("chat-message-")
	if err != nil {
		return w.fail(ctx, current, "message_id_failed")
	}
	usage := agentruntime.Usage{InputTokens: final.InputTokens, OutputTokens: final.OutputTokens, TotalTokens: final.InputTokens + final.OutputTokens}
	data, _ := json.Marshal(map[string]any{"status": "succeeded", "usage": usage, "runtimeId": plan.runtimeID})
	_, _, err = w.config.Repository.Apply(ctx, current, Update{Disposition: Complete, Checkpoint: current.Job.Checkpoint, ExpectedRevision: current.Turn.Revision,
		Event: Event{Type: EventTurnSucceeded, Data: data}, AssistantMessage: &Message{ID: messageID, ConversationID: lease.Turn.ConversationID, TurnID: lease.Turn.ID, Role: "assistant", Text: text, CreatedAt: time.Now().UTC()}})
	if err != nil {
		return err
	}
	return plan.telemetry.recordCompletion(ctx, final)
}

// logNativeSessionFailure records a native session failure that the runtime
// did not itself report. A terminal `failed` frame carrying an errorCode is
// the runtime's own rejection: it is already persisted as an ACP event and
// shown on the Turn, so it is not repeated here. Everything else — a lost
// transport, a rejected or truncated event stream, a revoked lease or policy —
// would otherwise leave no trace at all, which is how a stream rejected at one
// event kind looked like a silent Runner failure.
//
// Only the Turn identifiers, the sequence reached and a sanitized error
// summary are logged: never the request body, a stream frame or a credential.
func logNativeSessionFailure(stage, conversationID, turnID string, sequence uint64, final agentbotv1.Event, code string, cause error, apiKey string) {
	if final.Kind == "failed" && final.ErrorCode != "" {
		return
	}
	slog.Warn("native agent session turn did not complete",
		"stage", stage, "conversationId", conversationID, "turnId", turnID,
		"sequenceReached", sequence, "failureReason", code,
		"error", redactedSessionFailure(cause, apiKey))
}

// redactedSessionFailure reduces a native session error to one safe log line.
// The known sentinels get fixed text; anything else is flattened to a single
// bounded line with the model credential removed.
func redactedSessionFailure(err error, apiKey string) string {
	switch {
	case err == nil:
		return "stream ended without a terminal completed event"
	case errors.Is(err, context.DeadlineExceeded):
		return "turn deadline exceeded"
	case errors.Is(err, context.Canceled):
		return "turn canceled: lease, policy or principal changed"
	}
	message := strings.Join(strings.Fields(err.Error()), " ")
	if apiKey != "" {
		message = strings.ReplaceAll(message, apiKey, "[REDACTED]")
	}
	if len(message) > 256 {
		message = truncateUTF8(message, 256) + "…"
	}
	return message
}

func stableAgentSessionModelIdentity(model ModelLock) string {
	identity := []string{model.GatewayID, model.LogicalModel, model.ProviderID, string(model.Protocol), model.ModelID}
	if model.SubscriptionRevision != "" {
		identity = append(identity, model.SubscriptionRevision)
	}
	encoded, _ := json.Marshal(identity)
	return fmt.Sprintf("sha256:%x", sha256.Sum256(encoded))
}

// agentSessionFailureMessage explains a native session failure for the
// user. host names the machine running the session ("开发机" or the Cowork
// Runner) so the same codes read correctly for both native hosts.
func agentSessionFailureMessage(code string, err error, host string) string {
	if strings.TrimSpace(host) == "" {
		host = "开发机"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return host + "中的 Agent 本轮执行超时，请查看执行记录后继续。"
	}
	if errors.Is(err, context.Canceled) {
		return host + "中的 Agent 本轮执行已停止，或会话权限发生变化。"
	}
	for stage, label := range map[string]string{"prepare": "运行时准备", "command": "命令启动", "initialize": "协议初始化", "authenticate": "模型认证", "new": "新建会话", "load": "恢复会话"} {
		if code == "session_start_"+stage+"_failed" || code == "session_reload_"+stage+"_failed" {
			return host + "中的 Agent 在" + label + "阶段失败，请查看 ACP 执行记录。"
		}
	}
	switch code {
	case "provider_error":
		return "模型服务未能完成本轮请求，请查看 ACP 错误详情并检查模型与工具兼容性。"
	case "auth_required":
		return "模型服务认证失败，请检查当前 Gateway 凭据。"
	case "rate_limited":
		return "模型服务请求受限，请稍后重试或检查服务配额。"
	case "work_mode_unsupported":
		return "当前 Agent 不支持所选工作模式，请切换工作模式或升级运行时。"
	case "action_mode_unsupported":
		return "当前 Agent 不支持所选运行模式，请切换模式或检查运行时版本。"
	case "resume_unsupported", "session_recovery_failed", "session_reload_failed", "recovery_failed":
		return "当前 Agent 无法恢复原生会话。文件已保留，请检查运行时恢复能力。"
	case "runtime_conflict", "runtime_mismatch", "model_unsupported", "model_incompatible", "model_switch_unsupported":
		return "当前会话的 Agent 运行时或模型不兼容，请选择兼容模型。"
	case "turn_ambiguous", "execution_ambiguous", "ambiguous_recovery":
		return "上次执行中断，结果尚未确认；为避免重复修改，未自动重放该轮。"
	case "runtime_capacity":
		return host + "中的 Agent 会话执行容量已满，请等待正在运行的会话结束。"
	case "replay_expired":
		return "本轮" + host + "事件已超出保留期限，未重新执行；请查看平台保留的会话记录。"
	case "permission_interrupted":
		return host + "在等待权限批准期间已休眠或重启，批准权限请求后可自动恢复并继续执行。"
	case "session_lost":
		return host + "中的原生 Agent 进程已退出，请检查本轮记录和运行时恢复状态。"
	default:
		return host + " Agent 会话未完成，请检查" + host + "运行状态与 Agent 运行时版本。"
	}
}

func sandboxNeedsWakeForPermission(state PersonalSandboxSnapshot) bool {
	return !state.Ready && (state.Stopped || state.ColdOrWaking)
}

func (a *Application) wakeSandboxForPermission(ctx context.Context, principal iam.Principal, workspaceID string) error {
	if a == nil || a.sandboxCoordinator == nil {
		return nil
	}
	state, err := a.sandboxCoordinator.PersonalSandboxState(ctx, principal)
	if errors.Is(err, ErrSandboxRecoveryRequired) || state.RecoveryRequired {
		return ErrSandboxRecoveryRequired
	}
	if err == nil && sandboxNeedsWakeForPermission(state) {
		return a.ensureAndPollSandboxWake(ctx, principal, workspaceID)
	}
	return nil
}

func (a *Application) ensureAndPollSandboxWake(ctx context.Context, principal iam.Principal, workspaceID string) error {
	snapshot, ensureErr := a.sandboxCoordinator.EnsurePersonalSandbox(ctx, principal, workspaceID)
	if errors.Is(ensureErr, ErrSandboxRecoveryRequired) || snapshot.RecoveryRequired {
		return ErrSandboxRecoveryRequired
	}
	if ensureErr != nil {
		return ErrAgentServerUnavailable
	}
	if snapshot.Ready {
		return nil
	}
	return a.pollPermissionSandboxReady(ctx, principal)
}

func (a *Application) pollPermissionSandboxReady(ctx context.Context, principal iam.Principal) error {
	deadline := time.Now().Add(permissionWakeTimeout)
	ticker := time.NewTicker(permissionWakePollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ErrSandboxWaking
		case <-ticker.C:
			state, err := a.sandboxCoordinator.PersonalSandboxState(ctx, principal)
			if errors.Is(err, ErrSandboxRecoveryRequired) || state.RecoveryRequired {
				return ErrSandboxRecoveryRequired
			}
			if err == nil && state.Ready {
				return nil
			}
			if time.Now().After(deadline) {
				return ErrSandboxWaking
			}
		}
	}
}

// Permission replies are authorized against the active or interrupted,
// owner-scoped Turn and an actual ACP request. The model cannot authorize itself.
func (a *Application) RespondAgentSessionPermission(ctx context.Context, principal iam.Principal, value agentbotv1.PermissionResponse) error {
	if err := validatePermissionResponseRequest(principal, value); err != nil {
		return err
	}
	if err := a.wakeSandboxForPermission(ctx, principal, value.WorkspaceID); err != nil {
		return err
	}
	detail, err := a.GetConversation(ctx, principal, value.WorkspaceID, value.ConversationID)
	if err != nil {
		return err
	}
	if err := authorizeTurnPermissionDecision(detail, value); err != nil {
		return err
	}
	return a.dispatchAuthorizedPermission(ctx, principal, value)
}

func validatePermissionResponseRequest(principal iam.Principal, value agentbotv1.PermissionResponse) error {
	if value.RuntimeGeneration != 0 || strings.TrimSpace(value.WorkspaceID) == "" || strings.TrimSpace(value.ConversationID) == "" ||
		strings.TrimSpace(value.TurnID) == "" || strings.TrimSpace(value.RequestID) == "" || strings.TrimSpace(value.OptionID) == "" {
		return ErrInvalid
	}
	if principal.SubjectID == "" || !principal.CanAccessWorkspace(value.WorkspaceID) {
		return ErrForbidden
	}
	return nil
}

func authorizeTurnPermissionDecision(detail ConversationDetail, value agentbotv1.PermissionResponse) error {
	if !nativeSessionType(detail.Conversation.Type) {
		return ErrInvalid
	}
	targetTurn := findTurnByID(detail.Turns, value.TurnID)
	if targetTurn == nil {
		return ErrConflict
	}
	permission, resolved := inspectTurnPermissionEvents(detail.Events, value.TurnID, value.RequestID)
	if !turnAcceptsPermissionDecision(targetTurn, resolved) {
		return ErrConflict
	}
	if !permissionHasOption(permission, value.OptionID) {
		return ErrInvalid
	}
	return nil
}

func turnAcceptsPermissionDecision(turn *Turn, resolved bool) bool {
	switch turn.Status {
	case TurnRunning:
		return !resolved
	case TurnFailed:
		return turn.FailureCode == "permission_interrupted" || (resolved && turn.FailureCode == "permission_denied")
	default:
		return false
	}
}

func findTurnByID(turns []Turn, turnID string) *Turn {
	for i := range turns {
		if turns[i].ID == turnID {
			return &turns[i]
		}
	}
	return nil
}

func inspectTurnPermissionEvents(events []Event, turnID, requestID string) (*agentbotv1.Permission, bool) {
	var permission *agentbotv1.Permission
	resolved := false
	for _, item := range events {
		if item.TurnID != turnID || item.Type != EventAgentACP {
			continue
		}
		var event agentbotv1.Event
		if json.Unmarshal(item.Data, &event) != nil || event.Permission == nil || event.Permission.ID != requestID {
			continue
		}
		switch event.Kind {
		case "permission":
			permission = event.Permission
		case "permission_resolved":
			resolved = true
		}
	}
	return permission, resolved
}

func permissionHasOption(permission *agentbotv1.Permission, optionID string) bool {
	if permission == nil {
		return false
	}
	for _, option := range permission.Options {
		if option.ID == optionID {
			return true
		}
	}
	return false
}

func (a *Application) dispatchAuthorizedPermission(ctx context.Context, principal iam.Principal, value agentbotv1.PermissionResponse) error {
	if a.localPermissions != nil {
		resolution, err := a.callLocalPermission(ctx, principal.SubjectID, value)
		if err != nil {
			return err
		}
		if resolution.ContinuationNeeded && resolution.Grant != nil {
			_, err = a.SubmitTurn(ctx, principal, SubmitTurnRequest{
				WorkspaceID:        value.WorkspaceID,
				ConversationID:     value.ConversationID,
				ConversationType:   ConversationTypeAgentSession,
				Text:               "用户已批准上一轮中断前的工具权限请求，请恢复会话并继续完成此前任务。",
				IdempotencyKey:     "permission-continuation:" + value.RequestID,
				ApprovedToolGrants: []agentbotv1.ApprovedToolGrant{*resolution.Grant},
			})
			return err
		}
		return nil
	}
	runtime, ok := a.workspace.(AgentSessionRuntime)
	if !ok {
		return ErrCapabilityUnavailable
	}
	return runtime.RespondAgentSessionPermission(ctx, principal, value)
}

func (a *Application) callLocalPermission(ctx context.Context, user string, value agentbotv1.PermissionResponse) (agentconversationv1.PermissionResolution, error) {
	if resolver, ok := a.localPermissions.(localPermissionResolutionResponder); ok {
		return resolver.RespondLocalPermissionResolution(ctx, user, value)
	}
	return agentconversationv1.PermissionResolution{}, a.localPermissions.RespondLocalPermission(ctx, user, value)
}

// truncateUTF8 cuts value to at most limit bytes without splitting a rune.
func truncateUTF8(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	cut := limit
	for cut > 0 && cut < len(value) && (value[cut]&0xC0) == 0x80 {
		cut--
	}
	return value[:cut]
}
