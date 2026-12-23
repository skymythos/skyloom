package collaboration

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	agentconversationv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type directDispatchRepository interface {
	DirectDispatch(context.Context, string, string, string, string, agentconversationv1.DirectDispatch) (agentconversationv1.DirectDispatchReceipt, error)
	FailDirectDispatch(context.Context, string, string, string, string, string) error
}

func stableDirectID(prefix, key string) string {
	sum := sha256.Sum256([]byte(prefix + "\x00" + key))
	return prefix + "-" + fmt.Sprintf("%x", sum[:16])
}

// DirectWorkDispatcher 定义直连协作向工作节点派发任务的端口。
type DirectWorkDispatcher interface {
	PrepareWorkDirect(context.Context, identity.Principal, DirectDispatchRequest, Session) (string, error)
	DispatchWorkDirect(context.Context, identity.Principal, string, DirectDispatchRequest, Session, string, string) (InvocationResult, error)
}

func (s *Service) AttachDirectWork(port DirectWorkDispatcher) { s.directWork = port }

// DispatchDirect 执行显式选择的协作成员派发。同一成员或主 Agent 有活动 Turn 时
// 拒绝新派发；不同成员可以同时运行，避免排队后密钥或授权快照失去原请求边界。
func (s *Service) DispatchDirect(ctx context.Context, principal identity.Principal, request DirectDispatchRequest) (DirectDispatchResult, error) {
	ctx = identity.WithPrincipal(ctx, principal)
	request = normalizeDirectRequest(request)
	local, ok := s.repository.(directDispatchRepository)
	if !ok || principal.SubjectID == "" || !principal.CanAccessWorkspace(request.WorkspaceID) {
		return DirectDispatchResult{}, ErrForbidden
	}
	if err := validateDirectDispatchRequest(request); err != nil {
		return DirectDispatchResult{}, err
	}
	session, err := s.resolveValidatedDirectSession(ctx, principal, &request)
	if err != nil {
		return DirectDispatchResult{}, err
	}
	document, turnID, invocationID, err := s.buildDirectDocument(ctx, principal, request, session)
	if err != nil {
		return DirectDispatchResult{}, err
	}
	return s.submitDirectDispatch(ctx, local, principal, request, session, document, turnID, invocationID)
}

func normalizeDirectRequest(request DirectDispatchRequest) DirectDispatchRequest {
	request.WorkspaceID = strings.TrimSpace(request.WorkspaceID)
	request.ConversationID = strings.TrimSpace(request.ConversationID)
	request.EmployeeID = strings.TrimSpace(request.EmployeeID)
	request.AgentAssetID = strings.TrimSpace(request.AgentAssetID)
	request.ReleaseVersion = strings.TrimPrefix(strings.TrimSpace(request.ReleaseVersion), "v")
	request.Instruction = strings.TrimSpace(request.Instruction)
	request.SessionID = strings.TrimSpace(request.SessionID)
	request.ActionMode = strings.TrimSpace(request.ActionMode)
	request.IdempotencyKey = strings.TrimSpace(request.IdempotencyKey)
	return request
}

func validateDirectDispatchRequest(request DirectDispatchRequest) error {
	if request.ConversationID == "" || request.Instruction == "" || len(request.Instruction) > 16000 || request.IdempotencyKey == "" {
		return ErrInvalid
	}
	if !validDirectActionMode(request.ActionMode) || !validDirectWorkIntent(request.WorkIntent, request.EmployeeID) {
		return ErrInvalid
	}
	return nil
}

func validDirectWorkIntent(workIntent, employeeID string) bool {
	if employeeID != "" && workIntent == "change" {
		return false
	}
	return workIntent == "" || workIntent == "assignment" || workIntent == "discussion" || workIntent == "change"
}

func (s *Service) resolveValidatedDirectSession(ctx context.Context, principal identity.Principal, request *DirectDispatchRequest) (Session, error) {
	if err := s.resolveDirectIdentity(ctx, principal, request); err != nil {
		return Session{}, err
	}
	session, err := s.prepareDirectMember(ctx, principal, *request, nil)
	if err != nil {
		return Session{}, err
	}
	if session.Status == SessionLeft {
		return Session{}, ErrConflict
	}
	if session.Agent.ExecutionKind != assetlibrary.AgentExecutionManagedRole {
		return Session{}, ErrUnsupportedBinding
	}
	if err = s.validateManagedLock(ctx, principal, session); err != nil {
		return Session{}, err
	}
	if session.ExecutionBinding == nil {
		return Session{}, ErrExecutionBindingRequired
	}
	return session, nil
}

func (s *Service) buildDirectDocument(ctx context.Context, principal identity.Principal, request DirectDispatchRequest, session Session) (agentconversationv1.DirectDispatch, string, string, error) {
	resolvedActionMode, err := s.effectiveDirectActionMode(ctx, principal, request.WorkspaceID, request.ActionMode)
	if err != nil {
		return agentconversationv1.DirectDispatch{}, "", "", err
	}
	scopedKey := strings.Join([]string{principal.SubjectID, request.WorkspaceID, request.ConversationID, request.IdempotencyKey}, "\x00")
	turnID := stableDirectID("role-turn", scopedKey)
	invocationID := stableDirectID("role-invocation", scopedKey)
	doc := agentconversationv1.DirectDispatch{ActionMode: resolvedActionMode, SessionID: session.ID, AgentAssetID: request.AgentAssetID, ReleaseVersion: request.ReleaseVersion, DisplayName: session.Agent.DisplayName, Instruction: request.Instruction, MessageID: stableDirectID("role-message", scopedKey), TurnID: turnID, RequestSHA256: directRequestDigest(principal.SubjectID, request, session.ID), ReadOnly: true}
	return doc, turnID, invocationID, nil
}

func directRequestDigest(subjectID string, request DirectDispatchRequest, sessionID string) string {
	parts := []string{subjectID, request.WorkspaceID, request.ConversationID, request.AgentAssetID, request.ReleaseVersion, sessionID, request.Instruction}
	if request.WorkIntent != "" || request.ExpectedRequirementRevision != 0 {
		parts = append(parts, request.WorkIntent, fmt.Sprint(request.ExpectedRequirementRevision))
	}
	if request.ActionMode != "" {
		parts = append(parts, "actionMode:"+request.ActionMode)
	}
	fingerprint := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return fmt.Sprintf("%x", fingerprint[:])
}

func (s *Service) submitDirectDispatch(ctx context.Context, local directDispatchRepository, principal identity.Principal, request DirectDispatchRequest, session Session, document agentconversationv1.DirectDispatch, turnID, invocationID string) (DirectDispatchResult, error) {
	stored, lookupErr := local.DirectDispatch(ctx, principal.SubjectID, request.WorkspaceID, request.ConversationID, request.IdempotencyKey, document)
	if lookupErr != nil && !errors.Is(lookupErr, ErrNotFound) {
		return DirectDispatchResult{}, lookupErr
	}
	if lookupErr == nil && stored.Status != "" {
		return s.replayDirectResult(ctx, principal, session, invocationID, stored)
	}
	workRoot, err := s.prepareDirectWorkRoot(ctx, principal, request, session, lookupErr == nil, stored.Acceptance.Turn.WorkRootID)
	if err != nil {
		return DirectDispatchResult{}, err
	}
	instructions, err := s.resolveDirectInstructions(ctx, principal, request)
	if err != nil {
		return DirectDispatchResult{}, err
	}
	document.ReadOnly, document.Instructions, document.WorkRootID = false, instructions, workRoot
	receipt, err := local.DirectDispatch(ctx, principal.SubjectID, request.WorkspaceID, request.ConversationID, request.IdempotencyKey, document)
	if err != nil {
		return DirectDispatchResult{}, err
	}
	if !receipt.Fresh && receipt.Status != "" {
		return s.replayDirectResult(ctx, principal, session, invocationID, receipt)
	}
	return s.dispatchDirectExecution(ctx, local, principal, request, session, workRoot, turnID, invocationID, receipt)
}

func (s *Service) replayDirectResult(ctx context.Context, principal identity.Principal, session Session, invocationID string, stored agentconversationv1.DirectDispatchReceipt) (DirectDispatchResult, error) {
	if err := s.authorizeRoleOutput(ctx, principal, session); err != nil {
		return DirectDispatchResult{}, err
	}
	return DirectDispatchResult{Session: session, Invocation: InvocationResult{InvocationID: invocationID, SessionID: session.ID, Status: SessionStatus(stored.Status), Text: stored.Text, ExecutionID: stored.ExecutionID}, Acceptance: stored.Acceptance}, nil
}

func (s *Service) prepareDirectWorkRoot(ctx context.Context, principal identity.Principal, request DirectDispatchRequest, session Session, hasStored bool, storedRoot string) (string, error) {
	workRoot := ""
	if s.directWork != nil && session.Agent.IdentitySource != "employee" {
		var err error
		workRoot, err = s.directWork.PrepareWorkDirect(ctx, principal, request, session)
		if err != nil {
			return "", err
		}
	} else if request.WorkIntent == "change" {
		return "", ErrUnsupportedBinding
	}
	if hasStored {
		return storedRoot, nil
	}
	return workRoot, nil
}

func (s *Service) resolveDirectInstructions(ctx context.Context, principal identity.Principal, request DirectDispatchRequest) (*agentconversationv1.InstructionSnapshot, error) {
	if s.directInstructions == nil {
		return nil, nil
	}
	resolved, err := s.directInstructions.PreviewInstructions(ctx, principal, request.WorkspaceID, request.ConversationID, "")
	if err != nil || resolved == nil {
		return nil, ErrExecutionUnavailable
	}
	snapshot := &agentconversationv1.InstructionSnapshot{CapturedAt: resolved.CapturedAt}
	for _, source := range resolved.Sources {
		if source.Kind == "personal" || source.Kind == "project" {
			source.Files = nil
			snapshot.Sources = append(snapshot.Sources, source)
		}
	}
	return snapshot, nil
}

func (s *Service) dispatchDirectExecution(ctx context.Context, local directDispatchRepository, principal identity.Principal, request DirectDispatchRequest, session Session, workRoot, turnID, invocationID string, receipt agentconversationv1.DirectDispatchReceipt) (DirectDispatchResult, error) {
	var (
		invocation InvocationResult
		err        error
	)
	if workRoot != "" {
		invocation, err = s.directWork.DispatchWorkDirect(ctx, principal, workRoot, request, session, turnID, invocationID)
	} else {
		invocation, err = s.Delegate(ctx, principal, InvocationRequest{InvocationID: invocationID, SessionID: session.ID, WorkspaceID: request.WorkspaceID, ConversationID: request.ConversationID, TurnID: turnID, Instruction: request.Instruction})
	}
	if err != nil && !errors.Is(err, ErrExecutionUnavailable) {
		code := "role_agent_invocation_failed"
		if errors.Is(err, ErrMemoryUnavailable) {
			code = "role_agent_memory_unavailable"
		}
		_ = local.FailDirectDispatch(context.WithoutCancel(ctx), principal.SubjectID, request.WorkspaceID, request.ConversationID, turnID, code)
		return DirectDispatchResult{}, err
	}
	if latest, getErr := s.repository.GetSession(ctx, session.ID); getErr == nil {
		session = latest
	}
	return DirectDispatchResult{Session: session, Invocation: invocation, Acceptance: receipt.Acceptance}, err
}

// PrepareDirectMember 创建/确认成员但不创建 Turn，不调用模型。它与 DispatchDirect 共用成员解析。
// binding 属于具体运行会话，不能写回全局角色或替换已有成员的模型/runtime 锁。
func (s *Service) PrepareDirectMember(ctx context.Context, principal identity.Principal, request DirectDispatchRequest, binding *ExecutionBinding) (Session, error) {
	ctx = identity.WithPrincipal(ctx, principal)
	if s == nil || principal.SubjectID == "" || !principal.CanAccessWorkspace(request.WorkspaceID) {
		return Session{}, ErrForbidden
	}
	if request.ConversationID == "" || request.AgentAssetID == "" || request.ReleaseVersion == "" || request.IdempotencyKey == "" {
		return Session{}, ErrInvalid
	}
	return s.prepareDirectMember(ctx, principal, request, binding)
}

func (s *Service) prepareDirectMember(ctx context.Context, principal identity.Principal, request DirectDispatchRequest, binding *ExecutionBinding) (Session, error) {
	if err := s.conversations.AuthorizeRoleAgentConversation(ctx, principal, request.WorkspaceID, request.ConversationID); err != nil {
		return Session{}, err
	}
	state, err := s.repository.ListConversation(ctx, principal.SubjectID, request.WorkspaceID, request.ConversationID)
	if err != nil {
		return Session{}, err
	}
	session, err := s.findOrCreateDirectSession(ctx, principal, request, binding, state.Sessions)
	if err != nil {
		return Session{}, err
	}
	if session.Status == SessionLeft {
		return Session{}, ErrConflict
	}
	if binding != nil && (session.ExecutionBinding == nil || !session.ExecutionBinding.Equal(*binding)) {
		return Session{}, ErrConflict
	}
	return session, nil
}

func (s *Service) findOrCreateDirectSession(ctx context.Context, principal identity.Principal, request DirectDispatchRequest, binding *ExecutionBinding, sessions []Session) (Session, error) {
	session, err := s.matchExistingDirectSession(ctx, principal, request, sessions)
	if err != nil {
		return Session{}, err
	}
	if session.ID != "" {
		return session, nil
	}
	recommendation, err := s.RecommendByUser(ctx, principal, RecommendRequest{WorkspaceID: request.WorkspaceID, ConversationID: request.ConversationID, AssetID: request.AgentAssetID, ReleaseVersion: request.ReleaseVersion, Reason: "用户通过结构化 @ 选择此成员并直接派发。", IdempotencyKey: "direct-member:" + request.IdempotencyKey})
	if err != nil {
		return Session{}, err
	}
	if recommendation.Agent.ExecutionKind != assetlibrary.AgentExecutionManagedRole {
		return Session{}, ErrExecutionBindingRequired
	}
	_, created, decideErr := s.Decide(ctx, principal, DecisionRequest{WorkspaceID: request.WorkspaceID, ConversationID: request.ConversationID, RecommendationID: recommendation.ID, Decision: RecommendationConfirmed, ExpectedRevision: recommendation.Revision, ExecutionBinding: binding})
	if decideErr != nil {
		return Session{}, decideErr
	}
	if created == nil {
		return Session{}, ErrConflict
	}
	return *created, nil
}

func (s *Service) matchExistingDirectSession(ctx context.Context, principal identity.Principal, request DirectDispatchRequest, sessions []Session) (Session, error) {
	if request.SessionID != "" {
		return findDirectSessionByID(sessions, request.SessionID, request.AgentAssetID, request.ReleaseVersion)
	}
	if !request.FreshBinding {
		return findActiveDirectSession(sessions, request.AgentAssetID, request.ReleaseVersion), nil
	}
	recommendation, err := s.repository.FindRecommendationByKey(ctx, principal.SubjectID, request.WorkspaceID, "direct-member:"+request.IdempotencyKey)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return Session{}, nil
		}
		return Session{}, err
	}
	for _, candidate := range sessions {
		if candidate.RecommendationID == recommendation.ID {
			return candidate, nil
		}
	}
	return Session{}, nil
}

func findActiveDirectSession(sessions []Session, assetID, releaseVersion string) Session {
	for _, candidate := range sessions {
		if candidate.Status != SessionLeft && candidate.Agent.AssetID == assetID && candidate.Agent.ReleaseVersion == releaseVersion {
			return candidate
		}
	}
	return Session{}
}

func findDirectSessionByID(sessions []Session, sessionID, assetID, releaseVersion string) (Session, error) {
	for _, candidate := range sessions {
		if candidate.ID != sessionID {
			continue
		}
		if candidate.Agent.AssetID != assetID || candidate.Agent.ReleaseVersion != releaseVersion {
			return Session{}, ErrConflict
		}
		return candidate, nil
	}
	return Session{}, ErrForbidden
}

// DirectInvocationIDs 返回 DirectDispatch 的确定性定位，供外部持久编排先记录意图。
func DirectInvocationIDs(owner, workspace, conversation, key string) (turnID, invocationID string) {
	scoped := strings.Join([]string{owner, workspace, conversation, key}, "\x00")
	return stableDirectID("role-turn", scoped), stableDirectID("role-invocation", scoped)
}

func validDirectActionMode(mode string) bool {
	return mode == "" || mode == "confirm_each" || mode == "smart_approval" || mode == "automatic"
}

func (s *Service) effectiveDirectActionMode(ctx context.Context, principal identity.Principal, workspaceID, requested string) (string, error) {
	if requested == "" || s.resolveDirectActionMode == nil {
		return requested, nil
	}
	resolved, err := s.resolveDirectActionMode(ctx, principal, workspaceID, requested)
	if err != nil {
		return "", err
	}
	if !validDirectActionMode(resolved) {
		return "", ErrInvalid
	}
	return resolved, nil
}
