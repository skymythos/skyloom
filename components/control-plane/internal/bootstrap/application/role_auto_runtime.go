package application

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration/managedruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration/runtimebridge"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
)

type roleAutoMembers interface {
	List(context.Context, identity.Principal, string, string) (collaboration.ConversationState, error)
	Delegate(context.Context, identity.Principal, collaboration.InvocationRequest) (collaboration.InvocationResult, error)
	LookupInvocation(context.Context, identity.Principal, collaboration.InvocationRequest) (collaboration.InvocationResult, error)
}
type roleAutoReceipts interface {
	FinalizeCollaboration(context.Context, string, string, string, api.CollaborationFinalization) error
	AcknowledgeCollaboration(context.Context, string, string, string, api.CollaborationAcknowledgement) error
	PendingCollaboration(context.Context, string) ([]api.CollaborationBatch, error)
	HasPendingCollaboration(context.Context, string, string, string) (bool, error)
}
type roleAutoRuntime struct {
	reports   *workReports
	learning  *employeelearning.Service
	employees interface {
		Get(context.Context, identity.Principal, string, employee.ExecutionScope) (employee.View, error)
		PrepareExecution(context.Context, identity.Principal, string, employee.ExecutionScope) (employee.View, error)
	}
	ack                   roleAutoReceipts
	mainTargets           collaboration.ExecutionTargetResolver
	threadExecutionCursor string
	nativeRootCursor      string
	reclamation           registeredExecutionReclaimer
	dispatchReclamation   *conversationworkspace.ExecutionReclaimer
	repo                  *collaborationrun.PostgresRepository
	service               *collaborationrun.Service
	authority             roleAutoAuthority
	control               roleAutoExecution
	roles                 roleAutoMembers
	bridge                cloudCapabilityBridge
	reconciler            *collaborationrun.Reconciler
	questions             ownerQuestionRuntime
	conversations         interface {
		GetConversation(context.Context, identity.Principal, string, string) (workspaceagent.ConversationDetail, error)
	}
	resolveProfile func(context.Context, identity.Principal, collaborationrun.ProfileQuery) (collaborationrun.ProfileResolution, error)
}

func configureRoleAutoRuntime(pool *pgxpool.Pool, roles *collaboration.Service, authority roleAutoAuthority, targets managedRoleExecutionClient, bridge cloudCapabilityBridge, owner string, upgrade bool, ack roleAutoReceipts) (*roleAutoRuntime, error) {
	repo, err := collaborationrun.NewPostgresRepository(pool)
	if err != nil {
		return nil, err
	}
	if err = migrateForStartup(upgrade, repo.Migrate); err != nil {
		return nil, err
	}
	authority.now = repo.Now
	authority.participants = repo.ListParticipants
	authority.historicalShareAuthorized = repo.HistoricalShareAuthorized
	authority.intakes = &groupIntakeAuthority{}
	service, err := collaborationrun.New(collaborationrun.Config{BudgetMode: collaborationrun.BudgetNone, Repository: repo, Authority: authority, Targets: authority, Checker: authority, ManagedRoles: hubManagedRoles{roles: roles}, ProofMaxAge: time.Minute, LeaseTTL: 2 * time.Minute, Owner: "role-auto-" + owner})
	if err != nil {
		return nil, err
	}
	a := &roleAutoRuntime{repo: repo, service: service, authority: authority, roles: roles, bridge: bridge, ack: ack}
	a.control = roleAutoExecution{repo: repo, principals: authority.principals, roles: roles, executions: targets, connectors: &capabilityConnectors{}, conversations: authority.chat, owner: authority.owner}
	a.reconciler, err = collaborationrun.NewReconciler(collaborationrun.ReconcilerConfig{Repository: repo, Control: a.control, Submitter: a, Checker: authority, Publisher: a, Advancer: a, Owner: "role-auto-reconcile-" + owner, LeaseTTL: time.Minute, PollInterval: time.Second, MaxPollInterval: 5 * time.Second, AuthorityInterval: 15 * time.Second, BatchSize: 100})
	return a, err
}

// Publish 观测协作事件。
func (a *roleAutoRuntime) Publish(ctx context.Context, event collaborationrun.Event) error {
	return a.observeEvent(ctx, event)
}

// 诊断只记录持久定位和状态。outbox event ID 可对重复发布去重，私有正文和令牌不进入日志。
func (a *roleAutoRuntime) observeEvent(ctx context.Context, event collaborationrun.Event) error {
	if strings.HasPrefix(event.RootID, "window:") {
		return nil
	}
	root, err := a.repo.GetRoot(ctx, event.RootID)
	if err != nil {
		return err
	}
	ctx, span := otel.Tracer("fusion.role-collaboration").Start(ctx, "role.collaboration.event")
	defer span.End()
	span.SetAttributes(attribute.String("run.id", root.ID), attribute.String("delegation.id", event.DelegationID), attribute.String("source.turn_id", root.SourceTurnID), attribute.String("event.type", event.Type))
	args := []any{"eventId", event.ID, "eventType", event.Type, "runId", root.ID, "delegationId", event.DelegationID, "ownerId", root.OwnerUserID, "workspaceId", root.WorkspaceID, "conversationId", root.ConversationID, "sourceTurnId", root.SourceTurnID, "coordinatorId", root.CoordinatorID, "state", root.State, "revision", root.Revision, "budgetMode", root.Limits.BudgetMode, "activeCount", root.ActiveCount, "delegationCount", root.AdmittedCount, "continuationCount", root.ContinuationCount}
	if sc := span.SpanContext(); sc.IsValid() {
		args = append(args, "traceId", sc.TraceID().String())
	}
	if event.DelegationID != "" {
		d, e := a.repo.GetDelegation(ctx, event.DelegationID)
		if e != nil {
			return e
		}
		args = append(args, "executionId", d.ExecutionID, "targetId", d.Execution.ID, "targetKind", d.Execution.Kind, "targetGeneration", d.Execution.Generation, "delegationState", d.State, "reason", d.LastError)
	}
	slog.InfoContext(ctx, "role collaboration state event", args...)
	return nil
}
func (a *roleAutoRuntime) Run(ctx context.Context) {
	stopMaterials := a.startMaterialWorkers(ctx)
	defer stopMaterials()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	pass := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			call, cancel := context.WithTimeout(ctx, 30*time.Second)
			report, err := a.reconciler.RunOnce(call)
			cancel()
			if ctx.Err() == nil && (err != nil || len(report.Errors) > 0) {
				slog.Warn("role automatic collaboration reconciliation incomplete", "failures", len(report.Errors))
			}
			if nativeErr := a.reconcileNativeRoots(ctx); nativeErr != nil && ctx.Err() == nil {
				slog.WarnContext(ctx, "native Main reconciliation incomplete", "error", nativeErr.Error())
			}
			if settleErr := a.reconcileThreadExecutions(ctx); settleErr != nil && ctx.Err() == nil {
				slog.WarnContext(ctx, "thread execution reconciliation incomplete", "error", settleErr.Error())
			}
			pass++
			if pass%10 == 0 && a.reports != nil {
				a.reports.reconcileCardsBounded(ctx)
			}
		}
	}
}

// HandleBatch 分发项目线程和原生协作回执批次。
func (a *roleAutoRuntime) HandleBatch(ctx context.Context, p identity.Principal, b api.CollaborationBatch) (bool, error) {
	if projectThreadBatch(b) {
		return a.handleThreadBatch(ctx, p, b)
	}
	return a.handleNativeBatch(ctx, p, b)
}

func (a *roleAutoRuntime) Prepare(ctx context.Context, p identity.Principal, in managedruntime.StartRequest) (*managedrole.Coordinator, error) {
	if a == nil {
		return nil, nil
	}
	activation, err := a.repo.CoordinatorInvocation(ctx, in.InvocationID)
	if errors.Is(err, collaborationrun.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	root, err := a.repo.GetRoot(ctx, activation.RootID)
	if err != nil {
		return nil, err
	}
	if root.State != collaborationrun.RootActive {
		return nil, collaborationrun.ErrRootNotActive
	}
	target, err := autoExecutionTarget(p.SubjectID, activation.Target)
	if err != nil {
		return nil, err
	}
	if root.OwnerUserID != p.SubjectID || root.CoordinatorID != in.Definition.AgentID || root.SourceTurnID != in.TurnID || root.WorkspaceID != in.Workspace.WorkspaceID || root.ConversationID != in.Workspace.ConversationID || activation.SessionID != in.SessionID || in.Target == nil || target != *in.Target {
		return nil, collaborationrun.ErrForbidden
	}
	tools, err := a.tools(p, root, activation)
	if err != nil {
		return nil, err
	}
	// 工具令牌只活过当前执行生命周期；仍受终态收敛与权限实时复验立即回收约束。
	grantCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 24*time.Hour)
	grantCtx = executionenvironment.WithMachine(grantCtx, target.MachineID)
	server, closeGrant, err := a.bridge.Open(grantCtx, p, "role-auto:"+in.InvocationID, in.InvocationID, root.WorkspaceID, tools)
	if err != nil {
		cancel()
		return nil, err
	}
	context.AfterFunc(grantCtx, func() { cancel(); closeGrant() })
	server.Name = "skymythos-role-coordinator"
	server.ReadOnlyTools = nil
	return &managedrole.Coordinator{RootID: root.ID, Server: server}, nil
}

func (a *roleAutoRuntime) tools(p identity.Principal, root collaborationrun.Root, activation collaborationrun.CoordinatorActivation) ([]agentruntime.RuntimeTool, error) {
	defs := []agentruntime.RuntimeToolDefinition{
		{Kind: agentruntime.RuntimeToolQuery, Name: "skymythos_role_members", Version: "v1", Description: "列出本次人类任务已固定的协作成员。", InputSchema: json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`), OutputSchema: json.RawMessage(`{"type":"object","additionalProperties":true}`), Timeout: 10 * time.Second, MaxOutputBytes: 64 << 10},
		{Kind: agentruntime.RuntimeToolCommand, Name: "skymythos_role_delegate", Version: "v1", Description: "委派给固定成员。成功后结束本轮，系统将带回结果续接你。reworkOf 仅允许对已有终态任务返工一次。", InputSchema: json.RawMessage(`{"type":"object","required":["sessionId","instruction"],"properties":{"sessionId":{"type":"string","maxLength":128},"instruction":{"type":"string","minLength":1,"maxLength":16000},"reworkOf":{"type":"string","maxLength":128}},"additionalProperties":false}`), OutputSchema: json.RawMessage(`{"type":"object","additionalProperties":true}`), Timeout: 90 * time.Second, MaxOutputBytes: 32 << 10},
		{Kind: agentruntime.RuntimeToolQuery, Name: "skymythos_role_search", Version: "v1", Description: "搜索当前真人可用的平台托管角色。外部 A2A 不进入自动招募。", InputSchema: json.RawMessage(`{"type":"object","properties":{"query":{"type":"string","maxLength":200}},"additionalProperties":false}`), OutputSchema: json.RawMessage(`{"type":"object","additionalProperties":true}`), Timeout: 10 * time.Second, MaxOutputBytes: 64 << 10},
		{Kind: agentruntime.RuntimeToolCommand, Name: "skymythos_role_ensure_member", Version: "v1", Description: "使用 employeeId 准备本人员工的当前配置并加入当前 Work。Hub 角色使用 agentId 与发布引用。sessionId 为空时只记录 preparing。", InputSchema: json.RawMessage(`{"type":"object","anyOf":[{"required":["employeeId"]},{"required":["agentId","releaseId","releaseDigest"]}],"properties":{"commandId":{"type":"string","maxLength":128},"employeeId":{"type":"string"},"agentId":{"type":"string"},"releaseId":{"type":"string"},"releaseDigest":{"type":"string"},"profileDigest":{"type":"string"},"sessionId":{"type":"string"},"assign":{"type":"boolean"}},"additionalProperties":false}`), OutputSchema: json.RawMessage(`{"type":"object","additionalProperties":true}`), Timeout: 20 * time.Second, MaxOutputBytes: 32 << 10},
	}
	if a.learning != nil {
		defs = append(defs, agentruntime.RuntimeToolDefinition{Kind: agentruntime.RuntimeToolQuery, Name: "skymythos_employee_methods", Version: "v1", Description: "列出本人Root可试用的方法候选与已验证方法。候选需要通过apply_method真实执行并通过工作审查，不是已生效方法。", InputSchema: json.RawMessage(`{"type":"object","properties":{"employeeId":{"type":"string"}},"additionalProperties":false}`), OutputSchema: json.RawMessage(`{"type":"object","additionalProperties":true}`), Timeout: 10 * time.Second, MaxOutputBytes: 64 << 10})
		defs = append(defs, agentruntime.RuntimeToolDefinition{Kind: agentruntime.RuntimeToolCommand, Name: "skymythos_employee_apply_method", Version: "v1", Description: "按指定员工方法的固定版本真实委派执行。候选也可试用；只有实际成功执行且当前工作tested审查通过才记录应用，不以阅读/声明采用计数。", InputSchema: json.RawMessage(`{"type":"object","required":["employeeId","entryId","revision","sessionId","instruction"],"properties":{"employeeId":{"type":"string"},"entryId":{"type":"string"},"revision":{"type":"integer","minimum":1},"sessionId":{"type":"string"},"instruction":{"type":"string","minLength":1,"maxLength":12000}},"additionalProperties":false}`), OutputSchema: json.RawMessage(`{"type":"object","additionalProperties":true}`), Timeout: 90 * time.Second, MaxOutputBytes: 32 << 10})
	}
	return agentruntime.NewRuntimeTools(defs, agentruntime.RuntimeToolExecutorFunc(func(ctx context.Context, call agentruntime.RuntimeToolCall) (output json.RawMessage, err error) {
		defer func() { err = runtimebridge.RuntimeToolFailure(err) }()
		current, err := a.repo.Coordinator(ctx, root.ID)
		if err != nil {
			return nil, err
		}
		if current.InvocationID != activation.InvocationID || current.State == "terminal" || current.State == "queued" {
			return nil, collaborationrun.ErrNotCoordinator
		}
		verdict, err := a.authority.CheckAuthority(ctx, root)
		if err != nil {
			return nil, err
		}
		if !verdict.Valid {
			return nil, collaborationrun.ErrForbidden
		}
		switch call.Name {
		case "skymythos_role_members__v1":
			participants, err := a.repo.ListParticipants(ctx, root.ID)
			if err != nil {
				return nil, err
			}
			return json.Marshal(map[string]any{"members": participants})
		case "skymythos_employee_methods__v1":
			return a.employeeMethodCandidates(ctx, p, root, call.Arguments)
		case "skymythos_employee_apply_method__v1":
			return a.applyEmployeeMethod(ctx, p, root, activation, call.Arguments)
		case "skymythos_role_delegate__v1":
			var q struct {
				SessionID   string `json:"sessionId"`
				Instruction string `json:"instruction"`
				ReworkOf    string `json:"reworkOf"`
			}
			if json.Unmarshal(call.Arguments, &q) != nil {
				return nil, collaborationrun.ErrInvalid
			}
			id := "auto-" + roleAutoDigest([]string{root.ID, activation.InvocationID, q.SessionID, strings.TrimSpace(q.Instruction), q.ReworkOf})[:40]
			dispatch := func() (collaborationrun.Delegation, error) {
				return a.service.Dispatch(ctx, p, collaborationrun.DispatchRequest{RootID: root.ID, CoordinatorID: root.CoordinatorID, DelegationID: id, TargetSessionID: q.SessionID, Instruction: q.Instruction, ReworkOf: q.ReworkOf}, a.control)
			}
			d, err := dispatch()
			if errors.Is(err, collaborationrun.ErrTargetNotInRoot) && a.autoEnrollDelegateTarget(ctx, p, root, q.SessionID) == nil {
				d, err = dispatch()
			}
			if err != nil {
				return nil, err
			}
			return json.Marshal(map[string]any{"invocationId": d.ID, "sessionId": d.TargetSessionID, "status": d.State})
		case "skymythos_role_search__v1":
			return a.searchLedRoles(ctx, p, root, call.Arguments)
		case "skymythos_role_ensure_member__v1":
			return a.ensureLedMember(ctx, p, root, call.Arguments)
		default:
			return nil, collaborationrun.ErrInvalid
		}
	}))
}

// SubmitContinuation 接受的是固定根的持久协调者意图；不会伪造新的用户消息。
func (a *roleAutoRuntime) SubmitContinuation(ctx context.Context, in collaborationrun.ContinuationIntent) (string, error) {
	root, err := a.repo.GetRoot(ctx, in.RootID)
	if err != nil {
		return "", err
	}
	if root.OwnerUserID != in.OwnerUserID || root.WorkspaceID != in.WorkspaceID || root.ConversationID != in.ConversationID {
		return "", collaborationrun.ErrForbidden
	}
	verdict, err := a.authority.CheckAuthority(ctx, root)
	if err != nil {
		return "", err
	}
	if !verdict.Valid {
		return "", collaborationrun.ErrForbidden
	}
	activation, err := a.repo.EnqueueCoordinator(ctx, in.Permit)
	if err != nil {
		return "", err
	}
	if a.mainTargets != nil && root.ContractVersion == collaborationrun.ContractFusionBot && activation.SessionID == root.CoordinatorSessionID {
		if err := a.startNativeContinuation(ctx, pForNative(root), root, activation, in.Permit.Fence); err != nil {
			return "", err
		}
	}
	return activation.InvocationID, nil
}

func (a *roleAutoRuntime) authorizeExecutionReclamation(ctx context.Context, expected conversationworkspace.RegisteredTurn) (conversationworkspace.RegisteredTurn, error) {
	root, err := a.repo.GetRoot(ctx, expected.RootID)
	if err != nil {
		return conversationworkspace.RegisteredTurn{}, err
	}
	if root.State != collaborationrun.RootCancelling || root.ContractVersion != collaborationrun.ContractFusionBot {
		return conversationworkspace.RegisteredTurn{}, collaborationrun.ErrForbidden
	}
	var canonical conversationworkspace.RegisteredTurn
	switch expected.Kind {
	case conversationworkspace.ReclaimThread, conversationworkspace.ReclaimThreadSource:
		canonical, err = a.registeredThreadReclamation(ctx, root, expected.RegistrationID, expected.Kind)
	case conversationworkspace.ReclaimCoordinator:
		canonical, err = a.registeredCoordinatorReclamation(ctx, root, expected.RegistrationID)
	default:
		return canonical, collaborationrun.ErrForbidden
	}
	if err != nil {
		return canonical, err
	}
	if canonical != expected {
		return conversationworkspace.RegisteredTurn{}, collaborationrun.ErrForbidden
	}
	return canonical, nil
}

func (a *roleAutoRuntime) registeredThreadReclamation(ctx context.Context, root collaborationrun.Root, id string, kind conversationworkspace.ReclamationKind) (conversationworkspace.RegisteredTurn, error) {
	value, err := a.repo.ThreadExecution(ctx, id)
	if err != nil {
		return conversationworkspace.RegisteredTurn{}, err
	}
	if value.RootID != root.ID || value.OwnerUserID != root.OwnerUserID || value.WorkspaceID != root.WorkspaceID || value.ParentConversationID != root.ConversationID || value.State == collaborationrun.ThreadTerminal {
		return conversationworkspace.RegisteredTurn{}, collaborationrun.ErrForbidden
	}
	return registeredThreadTurn(value, kind)
}

func registeredThreadTurn(value collaborationrun.ThreadExecution, kind conversationworkspace.ReclamationKind) (conversationworkspace.RegisteredTurn, error) {
	ref, err := registeredReclamation(value.RootID, value.ID, value.OwnerUserID, value.WorkspaceID, kind, value.Target)
	if err != nil {
		return ref, err
	}
	ref.ConversationID, ref.TurnID = value.ConversationID, value.TurnID
	ref.SourceTurnID, ref.ParentConversationID = value.SourceTurnID, value.ParentConversationID
	if kind == conversationworkspace.ReclaimThreadSource {
		ref.ConversationID, ref.TurnID = value.ParentConversationID, value.SourceTurnID
		ref.SourceTurnID, ref.ParentConversationID = "", ""
	}
	return ref, nil
}

func (a *roleAutoRuntime) registeredCoordinatorReclamation(ctx context.Context, root collaborationrun.Root, id string) (conversationworkspace.RegisteredTurn, error) {
	value, err := a.repo.CoordinatorRegistration(ctx, id)
	if err != nil {
		return conversationworkspace.RegisteredTurn{}, err
	}
	if value.RootID != root.ID || value.SessionID != root.ConversationID || value.SessionID != root.CoordinatorSessionID || value.State == "terminal" || value.NativeTurnID == "" {
		return conversationworkspace.RegisteredTurn{}, collaborationrun.ErrForbidden
	}
	return registeredCoordinatorTurn(root, value)
}

func registeredCoordinatorTurn(root collaborationrun.Root, value collaborationrun.CoordinatorActivation) (conversationworkspace.RegisteredTurn, error) {
	ref, err := registeredReclamation(root.ID, value.ID, root.OwnerUserID, root.WorkspaceID, conversationworkspace.ReclaimCoordinator, value.Target)
	ref.ConversationID, ref.TurnID = root.ConversationID, value.NativeTurnID
	ref.ContinuationID = value.ContinuationID
	return ref, err
}

func registeredReclamation(root, id, owner, workspace string, kind conversationworkspace.ReclamationKind, target collaborationrun.ExecutionTarget) (conversationworkspace.RegisteredTurn, error) {
	if target.Generation <= 0 {
		return conversationworkspace.RegisteredTurn{}, collaborationrun.ErrTargetMismatch
	}
	return conversationworkspace.RegisteredTurn{RootID: root, RegistrationID: id, Kind: kind, OwnerUserID: owner, WorkspaceID: workspace, TargetKind: string(target.Kind), TargetID: target.ID, Generation: uint64(target.Generation)}, nil
}
