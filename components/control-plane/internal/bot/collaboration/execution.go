package collaboration

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	rolememory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/role"
	contentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/chatcontent"
	"github.com/google/uuid"
)

type InvokeInput struct {
	ExecutionBinding *ExecutionBinding
	// ExecutionTarget 是 Working 意图持久化的原云环境事实；Start 重试、Poll、Cancel 与对账必须使用它。
	ExecutionTarget *ExecutionTarget
	Configuration   json.RawMessage `json:"-"`
	InvocationID    string
	ConversationID  string
	SessionID       string
	TurnID          string
	ExecutionID     string
	Instruction     string
	// Memory 是 managed 角色本次 invocation 的冻结私有记忆；A2A 与临时角色永远为 nil。
	Memory                   *FrozenMemory
	ProfileDigest            string
	CapabilitySnapshotDigest string
	CapabilityAllowance      *CapabilityAllowance
	RemoteContextID          string
	RemoteTaskID             string
}

type InvokeOutput struct {
	Content         []contentv1.Part
	Status          SessionStatus
	Text            string
	ExecutionID     string
	RemoteContextID string
	RemoteTaskID    string
}

type Invoker interface {
	Invoke(context.Context, identity.Principal, AgentLock, InvokeInput) (InvokeOutput, error)
}

// AsyncInvoker extends the synchronous A2A invocation contract for managed
// Role executions. Start is still Invoke; Poll never starts another execution.
type AsyncInvoker interface {
	Invoker
	Poll(context.Context, identity.Principal, AgentLock, InvokeInput) (InvokeOutput, error)
}

// ExecutionTargetResolver 从执行环境权威取得 owner 当前就绪的云环境事实。
type ExecutionTargetResolver interface {
	ResolveExecutionTarget(context.Context, identity.Principal, string, string) (ExecutionTarget, error)
}

type CancelInvoker interface {
	Cancel(context.Context, identity.Principal, AgentLock, InvokeInput) error
}

// ReconcileState 是撤权收束的只读结论；它不携带任何远端输出。
type ReconcileState string

const (
	// ReconcileRunning 表示原执行仍在运行或在等待输入；取消请求被受理也不算终态。
	ReconcileRunning ReconcileState = "running"
	// ReconcileTerminal 表示原执行回执明确处于 completed 或 failed。
	ReconcileTerminal ReconcileState = "terminal"
)

// ExecutionReconciler 是撤权后收束原执行所需的最小固定目标能力：
// 只针对 input 中固定的 workspace/conversation/ExecutionID（以及原 ExecutionBinding），
// 请求取消并只读核对状态；它不需要调用方仍有 workspace 访问权，也永不 Start、不迁移到别的执行环境，
// 且只返回状态，不返回任何远端输出。
type ExecutionReconciler interface {
	Reconcile(context.Context, identity.Principal, AgentLock, InvokeInput) (ReconcileState, error)
}

func (s *Service) CancelDirect(ctx context.Context, principal identity.Principal, workspaceID, conversationID, turnID string) error {
	ctx = identity.WithPrincipal(ctx, principal)
	workspaceID, conversationID, turnID = strings.TrimSpace(workspaceID), strings.TrimSpace(conversationID), strings.TrimSpace(turnID)
	if principal.SubjectID == "" || !principal.CanAccessWorkspace(workspaceID) || conversationID == "" || turnID == "" {
		return ErrForbidden
	}
	if err := s.conversations.AuthorizeRoleAgentConversation(ctx, principal, workspaceID, conversationID); err != nil {
		return err
	}
	state, err := s.repository.ListConversation(ctx, principal.SubjectID, workspaceID, conversationID)
	if err != nil {
		return err
	}
	for _, session := range state.Sessions {
		if !invocationActive(session) || session.LastInvocationTurnID != turnID {
			continue
		}
		if session.ExecutionID == "" {
			return s.convergeCanceledDirectSession(ctx, principal, session, turnID)
		}
		cancel, ok := s.invoker.(CancelInvoker)
		if !ok {
			return ErrExecutionUnavailable
		}
		return cancel.Cancel(ctx, principal, cloneAgentLock(session.Agent), InvokeInput{ExecutionTarget: cloneExecutionTarget(session.ExecutionTarget), ConversationID: conversationID, SessionID: session.ID, TurnID: turnID, ExecutionID: session.ExecutionID})
	}
	return ErrNotFound
}

func (s *Service) convergeCanceledDirectSession(ctx context.Context, principal identity.Principal, current Session, turnID string) error {
	now := s.now().UTC()
	next := cloneSession(current)
	next.Status, next.Revision, next.UpdatedAt, next.LastFailureCode = SessionReady, current.Revision+1, now, ""
	next.LastContent = nil
	data, _ := json.Marshal(map[string]string{"invocationId": current.LastInvocationID, "code": "invocation_canceled"})
	event := Event{ID: uuid.NewString(), ConversationID: current.ConversationID, SessionID: current.ID, TurnID: turnID, Type: EventInvocationFailed, ActorUserID: principal.SubjectID, Data: data, OccurredAt: now}
	updated, err := s.repository.UpdateSession(ctx, next, current.Revision, event)
	if err != nil {
		return err
	}
	s.settle(ctx, updated)
	return nil
}

// Delegate is called only by AgentBot's Control Plane-bound command tool. The
// remote Role Agent receives no platform tool handle and therefore cannot
// recommend or add another agent.
func (s *Service) Delegate(ctx context.Context, principal identity.Principal, request InvocationRequest) (InvocationResult, error) {
	request = normalizeInvocationRequest(request)
	if s == nil || s.invoker == nil {
		return InvocationResult{}, ErrInvocationFailed
	}
	if principal.SubjectID == "" || request.InvocationID == "" || request.SessionID == "" || request.WorkspaceID == "" || request.ConversationID == "" || request.TurnID == "" || request.Instruction == "" || len(request.Instruction) > 16000 {
		return InvocationResult{}, ErrInvalid
	}
	current, err := s.repository.GetSession(ctx, request.SessionID)
	if err != nil {
		return InvocationResult{}, err
	}
	if err = s.authorizeInvocationAccess(ctx, principal, request, current); err != nil {
		return InvocationResult{}, err
	}
	if current.Status == SessionLeft {
		return InvocationResult{}, ErrConflict
	}
	if invocationActive(current) {
		if current.LastInvocationID != request.InvocationID || current.LastInstruction != request.Instruction {
			return InvocationResult{}, ErrConflict
		}
		// A2A invocations have no durable execution identity to poll. Repeating
		// one while it is still in flight must remain a conflict, including
		// historical locks whose empty execution kind means A2A.
		if current.Agent.ExecutionKind != assetlibrary.AgentExecutionManagedRole {
			return InvocationResult{}, ErrConflict
		}
		if request, err = withPersistedInvocationTurn(request, current); err != nil {
			return InvocationResult{}, err
		}
		return s.poll(ctx, principal, request, current)
	}
	if current.LastInvocationID == request.InvocationID {
		if current.LastInstruction != request.Instruction {
			return InvocationResult{}, ErrConflict
		}
		if err = s.authorizeRoleOutput(ctx, principal, current); err != nil {
			return InvocationResult{}, err
		}
		s.settle(ctx, current)
		return invocationResult(current), nil
	}
	roleMemory := usesRoleMemory(current.Agent)
	var memoryFrame rolememory.Frame
	if roleMemory {
		// Frame 只来自服务端权威；缺、错或故障都在写入任何执行意图之前失败关闭。
		memoryFrame, err = s.deriveMemoryFrame(ctx, principal, current)
		if err != nil {
			return InvocationResult{}, err
		}
		memoryFrame.Query = request.Instruction
	}
	var configuration json.RawMessage
	invocationLock := cloneAgentLock(current.Agent)
	if usesA2AConfiguration(current.Agent) && current.Agent.ArtifactConfiguration != nil {
		if s.configurationResolver == nil {
			return InvocationResult{}, ErrInvocationFailed
		}
		payload, resolveErr := s.configurationResolver.ResolveRuntime(ctx, principal, current.WorkspaceID, "role-agent:"+current.RecommendationID, current.Agent.ArtifactConfiguration)
		if resolveErr != nil {
			return InvocationResult{}, resolveErr
		}
		if len(payload.Configurations) != 1 || !sameConfigurationSnapshots(current.Agent.ConfigurationSnapshots, payload.Snapshots()) {
			return InvocationResult{}, ErrConflict
		}
		configuration = payload.Configurations[0].Content
		config, parseErr := ParseRuntimeConfiguration(configuration)
		if parseErr != nil {
			return InvocationResult{}, ErrInvalid
		}
		resolvedURL, endpointErr := resolveInterfaceURL(current.Agent.InterfaceURL, config)
		if endpointErr != nil {
			return InvocationResult{}, ErrInvalid
		}
		invocationLock.InterfaceURL = resolvedURL
	}
	now := s.now().UTC()
	working := cloneSession(current)
	working.Status, working.Revision, working.UpdatedAt = SessionWorking, current.Revision+1, now
	working.LastInvocationID, working.LastInvocationTurnID, working.LastInstruction, working.ExecutionID, working.LastOutput, working.LastFailureCode = request.InvocationID, request.TurnID, request.Instruction, "", "", ""
	working.LastContent = nil
	working.MemoryIntent, working.ExecutionTarget = nil, nil
	working.CapabilityAllowance = cloneCapabilityAllowance(request.CapabilityAllowance)
	if current.Agent.ExecutionKind == assetlibrary.AgentExecutionManagedRole && s.executionTargets != nil {
		// 首次 Start 之前取得原目标事实，与 Working 意图同一次 CAS 持久化；取不到就不写意图、不执行。
		target, targetErr := s.executionTargets.ResolveExecutionTarget(ctx, principal, current.WorkspaceID, current.ConversationID)
		if targetErr != nil || target.OwnerID != principal.SubjectID || !target.Valid() {
			return InvocationResult{}, ErrExecutionUnavailable
		}
		working.ExecutionTarget = &target
	}
	if roleMemory {
		working.MemoryIntent = &MemoryIntent{Version: memoryIntentVersion, Phase: MemoryPhaseIntent, Frame: memoryFrame}
	}
	startData, _ := json.Marshal(map[string]string{"invocationId": request.InvocationID, "turnId": request.TurnID})
	startEvent := Event{ID: uuid.NewString(), ConversationID: current.ConversationID, SessionID: current.ID, TurnID: request.TurnID, Type: EventInvocationStarted, ActorUserID: principal.SubjectID, Data: startData, OccurredAt: now}
	working, err = s.repository.UpdateSession(ctx, working, current.Revision, startEvent)
	if err != nil {
		return InvocationResult{}, err
	}
	var frozen *FrozenMemory
	if roleMemory {
		if working, frozen, err = s.prepareRoleMemory(ctx, principal, working, request.TurnID); err != nil {
			return InvocationResult{}, err
		}
	}
	output, invokeErr := s.invoker.Invoke(ctx, principal, invocationLock, InvokeInput{
		ExecutionBinding: cloneExecutionBinding(current.ExecutionBinding), ExecutionTarget: cloneExecutionTarget(working.ExecutionTarget), Configuration: configuration, InvocationID: request.InvocationID, ConversationID: request.ConversationID, SessionID: request.SessionID, TurnID: request.TurnID, Instruction: request.Instruction, Memory: frozen,
		ProfileDigest: request.ProfileDigest, CapabilitySnapshotDigest: request.CapabilitySnapshotDigest, CapabilityAllowance: cloneCapabilityAllowance(request.CapabilityAllowance),
		RemoteContextID: working.RemoteContextID, RemoteTaskID: working.RemoteTaskID,
	})
	if invokeErr != nil {
		if errors.Is(invokeErr, ErrExecutionUnavailable) {
			return invocationResult(working), ErrExecutionUnavailable
		}
		return InvocationResult{}, s.failInvocation(ctx, principal, working, request.TurnID, request.InvocationID, invocationFailureCode(working.Agent), invokeErr)
	}
	if output.Status == SessionWorking {
		if strings.TrimSpace(output.ExecutionID) == "" {
			return InvocationResult{}, s.failInvocation(ctx, principal, working, request.TurnID, request.InvocationID, "execution_id_missing", ErrInvocationFailed)
		}
		next := cloneSession(working)
		next.Revision, next.UpdatedAt, next.ExecutionID = working.Revision+1, s.now().UTC(), strings.TrimSpace(output.ExecutionID)
		event := Event{ID: uuid.NewString(), ConversationID: next.ConversationID, SessionID: next.ID, TurnID: request.TurnID, Type: EventInvocationProgress, ActorUserID: principal.SubjectID, Data: json.RawMessage(`{"status":"working"}`), OccurredAt: next.UpdatedAt}
		if _, err = s.repository.UpdateSession(ctx, next, working.Revision, event); err != nil {
			return InvocationResult{}, err
		}
		return invocationResult(next), nil
	}
	return s.completeAuthorized(ctx, principal, working, request, output)
}

// Poll returns a persisted terminal result, or advances the exact in-flight
// invocation. It never starts a distinct execution. When Start returned after
// the first Working CAS but before its execution ID could be stored, Invoke is
// retried with the same invocation ID; managed runtimes must make that start
// idempotent.
func (s *Service) Poll(ctx context.Context, principal identity.Principal, request InvocationRequest) (InvocationResult, error) {
	return s.pollInvocation(ctx, principal, request, false)
}

// LookupInvocation 供结果未知的外部持久编排只读核对。即使 Start 回执未保存，也只用确定性
// executionId 查询原目标；从未发出的 Start 保持未知，不通过查询接口补发。
func (s *Service) LookupInvocation(ctx context.Context, principal identity.Principal, request InvocationRequest) (InvocationResult, error) {
	return s.pollInvocation(ctx, principal, request, true)
}

// ReconcileInvocationState 是内部编排的撤权/退役收束端口。归属与 invocation 必须与持久会话完全匹配；
// 最小 owner Principal 不授予执行权，只能取消原执行并读取没有输出的终态证明。
func (s *Service) ReconcileInvocationState(ctx context.Context, owner string, request InvocationRequest) (ReconcileState, error) {
	if s == nil || owner == "" {
		return ReconcileRunning, ErrInvalid
	}
	current, err := s.repository.GetSession(ctx, request.SessionID)
	if err != nil {
		return ReconcileRunning, err
	}
	if current.UserID != owner || current.WorkspaceID != request.WorkspaceID || current.ConversationID != request.ConversationID || current.LastInvocationID != request.InvocationID || current.LastInvocationTurnID != request.TurnID {
		return ReconcileRunning, ErrForbidden
	}
	id := originalExecutionID(current)
	reconciler, ok := s.invoker.(ExecutionReconciler)
	if id == "" || !ok || current.ExecutionTarget == nil || !current.ExecutionTarget.Valid() {
		return ReconcileRunning, ErrExecutionUnavailable
	}
	return reconciler.Reconcile(ctx, identity.Principal{SubjectID: owner}, cloneAgentLock(current.Agent), InvokeInput{ExecutionBinding: cloneExecutionBinding(current.ExecutionBinding), ExecutionTarget: cloneExecutionTarget(current.ExecutionTarget), ConversationID: current.ConversationID, SessionID: current.ID, InvocationID: current.LastInvocationID, TurnID: current.LastInvocationTurnID, ExecutionID: id})
}

// ReconcilePreparedInvocation 是仅供持久派发账本使用的收束端口。领域调用可能在保存
// Working 意图之前失败，此时仍须在原 Runner 上封住确定性的执行 ID，再查询退出证明。
// target 必须来自该账本 route 的不可变引用；本方法不 Start、不返回模型输出。
func (s *Service) ReconcilePreparedInvocation(ctx context.Context, owner string, request InvocationRequest, target ExecutionTarget) (ReconcileState, error) {
	request = normalizeInvocationRequest(request)
	if s == nil || owner == "" || request.InvocationID == "" || request.TurnID == "" || !target.Valid() || target.OwnerID != owner {
		return ReconcileRunning, ErrInvalid
	}
	current, err := s.repository.GetSession(ctx, request.SessionID)
	if err != nil {
		return ReconcileRunning, err
	}
	if current.UserID != owner || current.WorkspaceID != request.WorkspaceID || current.ConversationID != request.ConversationID {
		return ReconcileRunning, ErrForbidden
	}
	reconciler, ok := s.invoker.(ExecutionReconciler)
	if !ok {
		return ReconcileRunning, ErrExecutionUnavailable
	}
	return reconciler.Reconcile(ctx, identity.Principal{SubjectID: owner}, cloneAgentLock(current.Agent), InvokeInput{ExecutionTarget: &target, ConversationID: request.ConversationID, SessionID: request.SessionID, InvocationID: request.InvocationID, TurnID: request.TurnID, ExecutionID: managedrole.ExecutionID(request.InvocationID)})
}

func (s *Service) pollInvocation(ctx context.Context, principal identity.Principal, request InvocationRequest, lookupOnly bool) (InvocationResult, error) {
	ctx = identity.WithPrincipal(ctx, principal)
	request = normalizeInvocationRequest(request)
	if s == nil || s.invoker == nil || principal.SubjectID == "" || request.InvocationID == "" || request.SessionID == "" || request.WorkspaceID == "" || request.ConversationID == "" || request.TurnID == "" {
		return InvocationResult{}, ErrInvalid
	}
	current, err := s.repository.GetSession(ctx, request.SessionID)
	if err != nil {
		return InvocationResult{}, err
	}
	if err = s.authorizeInvocationAccess(ctx, principal, request, current); err != nil {
		return InvocationResult{}, err
	}
	// Poll is a managed-role recovery operation. External A2A calls are
	// synchronous and cannot be resumed through this endpoint.
	if current.Agent.ExecutionKind != assetlibrary.AgentExecutionManagedRole {
		return InvocationResult{}, ErrInvalid
	}
	if current.LastInvocationID != request.InvocationID {
		return InvocationResult{}, ErrConflict
	}
	if !invocationActive(current) {
		if err = s.authorizeRoleOutput(ctx, principal, current); err != nil {
			return InvocationResult{}, err
		}
		s.settle(ctx, current)
		return invocationResult(current), nil
	}
	if request, err = withPersistedInvocationTurn(request, current); err != nil {
		return InvocationResult{}, err
	}
	if lookupOnly && current.ExecutionID == "" {
		if current.ExecutionTarget == nil || !current.ExecutionTarget.Valid() || (usesRoleMemory(current.Agent) && (current.MemoryIntent == nil || current.MemoryIntent.Phase != MemoryPhaseFrozen)) {
			return InvocationResult{}, ErrExecutionUnavailable
		}
		// 仅本次查询使用推导值；真实 Get 回执确认之前不把它伪造成已受理证据。
		current.ExecutionID = managedrole.ExecutionID(request.InvocationID)
	}
	return s.poll(ctx, principal, request, current)
}

// authorizeInvocationAccess 是 Delegate/Poll 共用的前置授权。
//
// 会话归属不符（非本人、跨 workspace/conversation）永远直接拒绝，不触碰执行。
// 对本人已有的 Working managed 调用：
//   - 失去 workspace/会话授权（ErrForbidden）时不再向调用方返回任何进展，但会对原执行做一次
//     取消请求与只读核对（reconcileRevoked），避免撤权后运行继续无人管理；
//   - 能力锁校验失败（validateManagedLock）不阻塞已经取得执行 ID 的调用继续核对原执行；
//   - 依赖故障不是撤权，保持原错误且不取消、不改状态。
func (s *Service) authorizeInvocationAccess(ctx context.Context, principal identity.Principal, request InvocationRequest, current Session) error {
	if current.UserID != principal.SubjectID || current.WorkspaceID != request.WorkspaceID || current.ConversationID != request.ConversationID {
		return ErrForbidden
	}
	err := ErrForbidden
	if principal.CanAccessWorkspace(current.WorkspaceID) {
		err = s.conversations.AuthorizeRoleAgentConversation(ctx, principal, current.WorkspaceID, current.ConversationID)
	}
	if err != nil {
		if errors.Is(err, ErrForbidden) && invocationActive(current) && current.LastInvocationID == request.InvocationID {
			return s.reconcileRevoked(ctx, principal, current)
		}
		return err
	}
	if err = s.validateManagedLock(ctx, principal, current); err != nil {
		if invocationActive(current) && current.LastInvocationID == request.InvocationID && strings.TrimSpace(current.ExecutionID) != "" {
			return nil
		}
		return err
	}
	return nil
}

// settle 仅在会话持久证明该 invocation 终态时清理其调用回执（见 provenTerminal）。
func (s *Service) settle(ctx context.Context, session Session) {
	if s.contributions != nil && session.Status == SessionReady && provenTerminal(session) {
		_, _ = s.contributions.QueueOwner(ctx, session.UserID, session.ID, session.LastInvocationID)
	}
	s.discardRoleMemory(ctx, session, session.LastInvocationID)
}

func withPersistedInvocationTurn(request InvocationRequest, current Session) (InvocationRequest, error) {
	turnID := strings.TrimSpace(current.LastInvocationTurnID)
	if turnID == "" {
		// This feature has not been deployed, so a managed Working record cannot
		// legitimately predate this field. Never invent a foreign audit Turn.
		return InvocationRequest{}, ErrConflict
	}
	request.TurnID = turnID
	return request, nil
}

func (s *Service) poll(ctx context.Context, principal identity.Principal, request InvocationRequest, current Session) (InvocationResult, error) {
	async, ok := s.invoker.(AsyncInvoker)
	if !ok {
		return InvocationResult{}, s.failInvocation(ctx, principal, current, request.TurnID, request.InvocationID, "execution_poll_unsupported", ErrInvocationFailed)
	}
	var err error
	var frozen *FrozenMemory
	if usesRoleMemory(current.Agent) {
		if current.ExecutionID == "" {
			// 只有尚未取得执行回执时才需要上下文：恢复使用首次持久的 Frame，绝不重建。
			prepared, memoryContext, prepareErr := s.prepareRoleMemory(ctx, principal, current, request.TurnID)
			switch {
			case prepareErr == nil:
				current, frozen = prepared, memoryContext
			case errors.Is(prepareErr, ErrForbidden) && current.MemoryIntent != nil && current.MemoryIntent.Phase == MemoryPhaseFrozen:
				// 撤权后 Start 可能已经发出：绝不再 Start，只对确定性的原执行取消并只读核对。
				return InvocationResult{}, s.reconcileRevoked(ctx, principal, current)
			default:
				return InvocationResult{}, prepareErr
			}
		} else if current.MemoryIntent != nil {
			// 有效/撤权/未知三态：撤权收束原执行；未知（授权依赖故障）不释放输出、不取消、不终结。
			switch s.roleMemoryAccess(ctx, principal, current) {
			case memoryAccessRevoked:
				return InvocationResult{}, s.reconcileRevoked(ctx, principal, current)
			case memoryAccessUnknown:
				return InvocationResult{}, ErrMemoryUnavailable
			}
		}

	}
	input := InvokeInput{ExecutionBinding: cloneExecutionBinding(current.ExecutionBinding), ExecutionTarget: cloneExecutionTarget(current.ExecutionTarget), InvocationID: request.InvocationID, ConversationID: current.ConversationID, SessionID: current.ID, TurnID: request.TurnID, Instruction: current.LastInstruction, Memory: frozen, RemoteContextID: current.RemoteContextID, RemoteTaskID: current.RemoteTaskID, ExecutionID: current.ExecutionID}
	if current.CapabilityAllowance != nil {
		input.CapabilityAllowance = cloneCapabilityAllowance(current.CapabilityAllowance)
		input.ProfileDigest = current.CapabilityAllowance.ProfileDigest
		input.CapabilitySnapshotDigest = current.CapabilityAllowance.SnapshotDigest
	}
	var output InvokeOutput
	if current.ExecutionID == "" {
		output, err = s.invoker.Invoke(ctx, principal, cloneAgentLock(current.Agent), input)
	} else {
		output, err = async.Poll(ctx, principal, cloneAgentLock(current.Agent), input)
	}
	if err != nil {
		if errors.Is(err, ErrExecutionUnavailable) {
			return invocationResult(current), ErrExecutionUnavailable
		}
		return InvocationResult{}, s.failInvocation(ctx, principal, current, request.TurnID, request.InvocationID, "execution_poll_failed", err)
	}
	if output.Status == SessionWorking {
		if strings.TrimSpace(output.ExecutionID) == "" {
			return InvocationResult{}, s.failInvocation(ctx, principal, current, request.TurnID, request.InvocationID, "execution_id_missing", ErrInvocationFailed)
		}
		if current.ExecutionID == output.ExecutionID && current.Status == SessionWorking {
			return invocationResult(current), nil
		}
		next := cloneSession(current)
		next.Status, next.LastOutput = SessionWorking, ""
		next.Revision, next.UpdatedAt, next.ExecutionID = current.Revision+1, s.now().UTC(), strings.TrimSpace(output.ExecutionID)
		event := Event{ID: uuid.NewString(), ConversationID: next.ConversationID, SessionID: next.ID, TurnID: request.TurnID, Type: EventInvocationProgress, ActorUserID: principal.SubjectID, Data: json.RawMessage(`{"status":"working"}`), OccurredAt: next.UpdatedAt}
		if _, err = s.repository.UpdateSession(ctx, next, current.Revision, event); err != nil {
			return InvocationResult{}, err
		}
		return invocationResult(next), nil
	}
	return s.completeAuthorized(ctx, principal, current, request, output)
}

// completeAuthorized 在持久化完成事件、返回私有结果之前复核当前输出授权。
func (s *Service) completeAuthorized(ctx context.Context, principal identity.Principal, current Session, request InvocationRequest, output InvokeOutput) (InvocationResult, error) {
	var err error
	// 远端 Poll/Start 可能阻塞很久：返回后、持久化完成事件与返回私有结果前再复核一次当前授权。
	// 撤权则不写入输出（Ready 由原回执证明终止，记为 role_memory_revoked；input_required 走对账取消）；
	// 授权未知则不发布也不终结，保持 Working 以便授权恢复后重读同一原执行。
	if current.MemoryIntent != nil {
		probe := cloneSession(current)
		probe.LastOutput = strings.TrimSpace(output.Text)
		probe.LastContent = chatcontent.Clone(output.Content)
		switch err = s.authorizeRoleOutput(ctx, principal, probe); {
		case errors.Is(err, ErrForbidden):
			if output.Status == SessionReady {
				closed := cloneSession(current)
				if id := strings.TrimSpace(output.ExecutionID); id != "" {
					closed.ExecutionID = id
				}
				if failErr := s.failInvocation(ctx, principal, closed, request.TurnID, request.InvocationID, revokedFailureCode, ErrForbidden); failErr != nil && !errors.Is(failErr, ErrInvocationFailed) {
					return InvocationResult{}, failErr
				}
				return InvocationResult{}, ErrForbidden
			}
			return InvocationResult{}, s.reconcileRevoked(ctx, principal, current)
		case err != nil:
			return InvocationResult{}, err
		}
	}
	return s.completeInvocation(ctx, principal, current, request, output)
}

func (s *Service) completeInvocation(ctx context.Context, principal identity.Principal, working Session, request InvocationRequest, output InvokeOutput) (InvocationResult, error) {
	if (strings.TrimSpace(output.Text) == "" && (output.Status != SessionReady || len(output.Content) == 0)) || (output.Status != SessionReady && output.Status != SessionInputRequired) {
		return InvocationResult{}, s.failInvocation(ctx, principal, working, request.TurnID, request.InvocationID, "execution_output_invalid", ErrInvocationFailed)
	}
	output.Text = strings.TrimSpace(output.Text)
	if output.Status == SessionInputRequired && working.Agent.ExecutionKind == assetlibrary.AgentExecutionManagedRole {
		if output.ExecutionID == "" {
			return InvocationResult{}, ErrExecutionUnavailable
		}
		if working.Status == SessionInputRequired && working.ExecutionID == output.ExecutionID && working.LastOutput == output.Text {
			return invocationResult(working), nil
		}
		next := cloneSession(working)
		next.Status, next.ExecutionID, next.LastOutput = SessionInputRequired, output.ExecutionID, output.Text
		next.Revision, next.UpdatedAt = working.Revision+1, s.now().UTC()
		data, _ := json.Marshal(map[string]string{"invocationId": request.InvocationID, "status": string(next.Status)})
		event := Event{ID: uuid.NewString(), ConversationID: next.ConversationID, SessionID: next.ID, TurnID: request.TurnID, Type: EventInvocationProgress, ActorUserID: principal.SubjectID, Data: data, OccurredAt: next.UpdatedAt}
		if _, err := s.repository.UpdateSession(ctx, next, working.Revision, event); err != nil {
			return InvocationResult{}, err
		}
		return invocationResult(next), nil
	}
	// managed 角色不再把 Instruction+Outcome 写入旧记忆；业务沉淀（C2）尚未接通，
	// 状态必须如实为 not_collected，而不是 appended/learned。A2A 保持既有追加行为。
	memoryStatus := MemoryStatusNotCollected
	if s.contributions != nil && working.MemoryIntent != nil {
		// 在 Ready CAS 放行下一次调用之前保存证据。队列失败不改变业务成功；
		// 后续 Ready 重放继续尝试，来源由原执行只读回执校验，不信任当前 output 负载。
		if receipt, err := s.contributions.Queue(ctx, principal, working.ID, request.InvocationID); err == nil {
			memoryStatus = "pending"
			if receipt.Phase == "completed" {
				memoryStatus = "collected"
			}
		}
	}
	doneAt := s.now().UTC()
	done := cloneSession(working)
	done.Status, done.Revision, done.UpdatedAt = output.Status, working.Revision+1, doneAt
	done.RemoteContextID, done.RemoteTaskID, done.LastOutput = strings.TrimSpace(output.RemoteContextID), strings.TrimSpace(output.RemoteTaskID), output.Text
	done.LastContent = chatcontent.Clone(output.Content)
	if done.LastContent == nil {
		done.LastContent = chatcontent.FromResult(done.LastOutput, nil)
	}
	if executionID := strings.TrimSpace(output.ExecutionID); executionID != "" {
		done.ExecutionID = executionID
	}
	doneData, _ := json.Marshal(map[string]string{"invocationId": request.InvocationID, "status": string(output.Status), "memoryStatus": memoryStatus})
	doneEvent := Event{ID: uuid.NewString(), ConversationID: done.ConversationID, SessionID: done.ID, TurnID: request.TurnID, Type: EventInvocationDone, ActorUserID: principal.SubjectID, Data: doneData, OccurredAt: doneAt}
	if _, err := s.repository.UpdateSession(ctx, done, working.Revision, doneEvent); err != nil {
		return InvocationResult{}, err
	}
	s.settle(ctx, done)
	return invocationResult(done), nil
}

func normalizeInvocationRequest(request InvocationRequest) InvocationRequest {
	request.InvocationID = strings.TrimSpace(request.InvocationID)
	request.SessionID = strings.TrimSpace(request.SessionID)
	request.WorkspaceID = strings.TrimSpace(request.WorkspaceID)
	request.ConversationID = strings.TrimSpace(request.ConversationID)
	request.TurnID = strings.TrimSpace(request.TurnID)
	request.Instruction = strings.TrimSpace(request.Instruction)
	return request
}

func invocationActive(session Session) bool {
	return session.Status == SessionWorking || (session.Status == SessionInputRequired && session.Agent.ExecutionKind == assetlibrary.AgentExecutionManagedRole)
}

func invocationResult(session Session) InvocationResult {
	return InvocationResult{Content: chatcontent.Clone(session.LastContent), InvocationID: session.LastInvocationID, SessionID: session.ID, Status: session.Status, Text: session.LastOutput, ExecutionID: session.ExecutionID, RemoteContextID: session.RemoteContextID, RemoteTaskID: session.RemoteTaskID}
}

func invocationFailureCode(lock AgentLock) string {
	if lock.ExecutionKind == assetlibrary.AgentExecutionManagedRole {
		return "managed_role_invocation_failed"
	}
	return "a2a_invocation_failed"
}

// Empty executionKind is the historical persisted A2A representation.
func usesA2AConfiguration(lock AgentLock) bool {
	return lock.ExecutionKind != assetlibrary.AgentExecutionManagedRole
}

func (s *Service) validateManagedLock(ctx context.Context, principal identity.Principal, session Session) error {
	if session.Agent.ExecutionKind != assetlibrary.AgentExecutionManagedRole {
		return nil
	}
	if s.managedCapabilities == nil || session.Agent.ManagedRole == nil {
		return ErrAgentUnavailable
	}
	if err := s.managedCapabilities.ValidateManagedRoleCapabilities(ctx, principal, session.WorkspaceID, session.Agent.ManagedRole.CapabilityRefs); err != nil {
		return ErrAgentUnavailable
	}
	return nil
}

func (s *Service) failInvocation(ctx context.Context, principal identity.Principal, current Session, turnID, invocationID, code string, cause error) error {
	now := s.now().UTC()
	failed := cloneSession(current)
	failed.Status, failed.Revision, failed.UpdatedAt, failed.LastFailureCode = SessionFailed, current.Revision+1, now, code
	failed.LastContent = nil
	data, _ := json.Marshal(map[string]string{"invocationId": invocationID, "code": code})
	event := Event{ID: uuid.NewString(), ConversationID: current.ConversationID, SessionID: current.ID, TurnID: turnID, Type: EventInvocationFailed, ActorUserID: principal.SubjectID, Data: data, OccurredAt: now}
	if _, err := s.repository.UpdateSession(ctx, failed, current.Revision, event); err != nil {
		return err
	}
	s.settle(ctx, failed)
	if errors.Is(cause, ErrMemoryUnavailable) {
		return ErrMemoryUnavailable
	}
	if errors.Is(cause, ErrPersonalCredentialRequired) {
		return ErrPersonalCredentialRequired
	}
	return ErrInvocationFailed
}
