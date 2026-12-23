package workspaceagent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
)

var (
	// ErrSandboxWaking 表示个人开发沙箱正在唤醒，历史或上下文会在就绪后恢复。
	ErrSandboxWaking = errors.New("personal sandbox is waking up")
	// ErrSandboxRecoveryRequired 表示个人开发沙箱处于删除或恢复失败封闭态，必须人工处理恢复。
	ErrSandboxRecoveryRequired = errors.New("personal sandbox requires recovery")
)

// PersonalSandboxSnapshot 描述用户个人开发沙箱的当前可投递状态。
type PersonalSandboxSnapshot struct {
	Exists           bool
	Ready            bool
	Healthy          bool
	ColdOrWaking     bool
	Waking           bool
	Stopped          bool
	RecoveryRequired bool
	Generation       uint64
}

// SandboxEnvironmentCoordinator 协调个人开发沙箱的只读状态检查与幂等唤醒创建。
type SandboxEnvironmentCoordinator interface {
	PersonalSandboxState(context.Context, identity.Principal) (PersonalSandboxSnapshot, error)
	EnsurePersonalSandbox(context.Context, identity.Principal, string) (PersonalSandboxSnapshot, error)
}

// SetSandboxWake 为应用注入个人沙箱唤醒协调器、暂存存储及异步投递唤醒信号。
func (a *Application) SetSandboxWake(coordinator SandboxEnvironmentCoordinator, store *SandboxWakeStore, trigger func()) error {
	if a == nil || coordinator == nil || store == nil {
		return ErrInvalid
	}
	a.sandboxCoordinator = coordinator
	a.wakeStore = store
	a.wakeTrigger = trigger
	return nil
}

func (a *Application) notifyWakeWorker() {
	if a != nil && a.wakeTrigger != nil {
		a.wakeTrigger()
	}
}

func (a *Application) coldSandboxEligible(ctx context.Context, principal identity.Principal, request SubmitTurnRequest) bool {
	if shouldUsePGAuthorityEnv() {
		return false
	}
	if a == nil || a.wakeStore == nil || a.sandboxCoordinator == nil || request.bypassSandboxWake {
		return false
	}
	if !nativePersonalTurnScope(request) {
		return false
	}
	if isSandboxSubscription(request.ModelRef) {
		spec, ok := subscriptionSpecByGateway(request.ModelRef.GatewayID)
		if !ok || !directSandboxSubscription(ctx, principal, request.WorkspaceID) ||
			!request.isBoundPersonalOwner(principal.SubjectID) || !sandboxSubscriptionSubmitScope(request, spec) {
			return false
		}
	}
	return !a.isSharedScopeForWake(ctx, principal, request)
}

func nativePersonalTurnScope(request SubmitTurnRequest) bool {
	return request.ConversationType == ConversationTypeAgentSession && request.ModelSource != PersonalChatModelSource
}

func (a *Application) isSharedScopeForWake(ctx context.Context, principal identity.Principal, request SubmitTurnRequest) bool {
	if _, _, shared := SharedGroupAudience(ctx); shared {
		return true
	}
	if a.IsSharedConversation == nil || request.ConversationID == "" {
		return false
	}
	shared, err := a.IsSharedConversation(ctx, principal, request.WorkspaceID, request.ConversationID)
	return err == nil && shared
}

func (a *Application) shouldDeferForColdSandbox(ctx context.Context, principal identity.Principal, request SubmitTurnRequest) (bool, PersonalSandboxSnapshot, error) {
	if !a.coldSandboxEligible(ctx, principal, request) {
		return false, PersonalSandboxSnapshot{}, nil
	}
	snapshot, err := a.sandboxCoordinator.PersonalSandboxState(ctx, principal)
	if errors.Is(err, ErrSandboxRecoveryRequired) || snapshot.RecoveryRequired {
		return false, snapshot, ErrSandboxRecoveryRequired
	}
	if err == nil && (!snapshot.Ready || !snapshot.Healthy) && snapshot.ColdOrWaking {
		return true, snapshot, nil
	}
	return false, snapshot, nil
}

func (a *Application) submitOrDeferColdSandbox(ctx context.Context, principal identity.Principal, request SubmitTurnRequest) (bool, Acceptance, error) {
	deferTurn, _, err := a.shouldDeferForColdSandbox(ctx, principal, request)
	if err != nil {
		return true, Acceptance{}, err
	}
	if !deferTurn {
		return false, Acceptance{}, nil
	}
	accepted, deferErr := a.deferTurnForColdSandbox(ctx, principal, request, false)
	return true, accepted, deferErr
}

func (a *Application) handleColdSandboxSubmission(ctx context.Context, principal identity.Principal, request SubmitTurnRequest, workModeExplicit, isMainInput bool, findErr error) (bool, Acceptance, error) {
	findUnavailable := errors.Is(findErr, ErrAgentServerUnavailable)
	if !errors.Is(findErr, ErrNotFound) && !findUnavailable {
		return true, Acceptance{}, findErr
	}
	if request.ConversationType == "" {
		request.ConversationType = ConversationTypeAgentSession
	}
	if request.WorkMode == "" {
		request.WorkMode = WorkModeDefault
	}
	if existingWake, handled, replayErr := a.validateColdSandboxReplay(ctx, principal, request, workModeExplicit); handled {
		return true, existingWake, replayErr
	}
	deferTurn, _, wakeErr := a.shouldDeferForColdSandbox(ctx, principal, request)
	if wakeErr != nil {
		return true, Acceptance{}, wakeErr
	}
	if deferTurn {
		accepted, deferErr := a.deferTurnForColdSandbox(ctx, principal, request, isMainInput)
		return true, accepted, deferErr
	}
	if findUnavailable {
		return true, Acceptance{}, findErr
	}
	return false, Acceptance{}, nil
}

func (a *Application) retryUnavailableAsColdIntake(ctx context.Context, principal identity.Principal, request SubmitTurnRequest, cause error) (Acceptance, error) {
	if !errors.Is(cause, ErrAgentServerUnavailable) {
		return Acceptance{}, cause
	}
	if deferred, accepted, err := a.submitOrDeferColdSandbox(ctx, principal, request); deferred || err != nil {
		if err != nil {
			return Acceptance{}, err
		}
		return accepted, nil
	}
	return Acceptance{}, cause
}

func (a *Application) canFallbackColdActionMode(ctx context.Context, principal identity.Principal, workspaceID, conversationID string, cause error) bool {
	if a == nil || a.wakeStore == nil || (!errors.Is(cause, ErrAgentServerUnavailable) && !errors.Is(cause, ErrNotFound)) {
		return false
	}
	intakes, err := a.wakeStore.ListConversationIntakes(ctx, principal.SubjectID, workspaceID, conversationID)
	if err == nil && len(intakes) > 0 && hasNonHandedOffIntake(intakes) {
		return true
	}
	if !errors.Is(cause, ErrAgentServerUnavailable) {
		return false
	}
	cold, _ := a.coldSandboxDirectoryAvailable(ctx, principal)
	return cold
}

func (a *Application) validateColdSandboxReplay(ctx context.Context, principal identity.Principal, request SubmitTurnRequest, workModeExplicit bool) (Acceptance, bool, error) {
	if a == nil || a.wakeStore == nil || request.IdempotencyKey == "" || request.bypassSandboxWake {
		return Acceptance{}, false, nil
	}
	existing, err := a.wakeStore.FindIntakeByIdempotency(ctx, principal.SubjectID, request.WorkspaceID, request.IdempotencyKey)
	if errors.Is(err, ErrNotFound) {
		return Acceptance{}, false, nil
	}
	if err != nil {
		return Acceptance{}, false, err
	}
	if err := a.replaySubmissionWithWakeFallback(ctx, principal, request, existing.Acceptance, workModeExplicit); err != nil {
		return Acceptance{}, true, err
	}
	return existing.Acceptance, true, nil
}

func (a *Application) deferTurnForColdSandbox(ctx context.Context, principal identity.Principal, request SubmitTurnRequest, isMainInput bool) (Acceptance, error) {
	authorized, err := a.authorizeColdIntakeInputs(ctx, principal, request)
	if err != nil {
		return Acceptance{}, err
	}
	if err = a.validateColdIntakeTarget(ctx, principal, authorized); err != nil {
		return Acceptance{}, err
	}
	return a.persistColdSandboxIntake(ctx, principal, authorized, isMainInput)
}

func (a *Application) authorizeColdIntakeInputs(ctx context.Context, principal identity.Principal, request SubmitTurnRequest) (SubmitTurnRequest, error) {
	if len(request.SkillReferences) > 0 {
		if a.skills == nil {
			return request, ErrCapabilityUnavailable
		}
		resolved, err := a.skills.ResolveChatSkills(ctx, principal, request.WorkspaceID, request.SkillReferences)
		if err != nil {
			return request, err
		}
		request.SkillReferences = resolved
	}
	if request.DesignSession != nil {
		if a.designSessions == nil {
			return request, ErrInvalid
		}
		authorized, err := a.designSessions.AuthorizeDesignSession(ctx, principal, request.WorkspaceID, *request.DesignSession)
		if err != nil {
			return request, err
		}
		request.DesignSession = &authorized
	}
	return request, nil
}

func (a *Application) validateColdIntakeTarget(ctx context.Context, principal identity.Principal, request SubmitTurnRequest) error {
	if a.ValidateRuntimeTarget != nil {
		if err := a.ValidateRuntimeTarget(ctx, principal, request.WorkspaceID, request.ConversationID, request.ProjectID); err != nil {
			return err
		}
	}
	return a.validateColdExistingConversation(ctx, principal, request)
}

func (a *Application) validateColdExistingConversation(ctx context.Context, principal identity.Principal, request SubmitTurnRequest) error {
	if request.ConversationID == "" {
		return nil
	}
	cached, found, cacheInitialized, err := a.wakeStore.HasCachedOrIntakeConversation(ctx, principal.SubjectID, request.WorkspaceID, request.ConversationID)
	if err != nil {
		return err
	}
	if !found {
		if cacheInitialized {
			return ErrNotFound
		}
		return nil
	}
	return validateColdConversationMatch(cached, request)
}

func validateColdConversationMatch(cached Conversation, request SubmitTurnRequest) error {
	if cached.WorkspaceID != "" && cached.WorkspaceID != request.WorkspaceID {
		return ErrWorkspaceMismatch
	}
	if request.ProjectID != "" && cached.ProjectID != "" && request.ProjectID != cached.ProjectID {
		return ErrConflict
	}
	if cached.Type != "" && cached.Type != request.ConversationType {
		return ErrConflict
	}
	return nil
}

func (a *Application) persistColdSandboxIntake(ctx context.Context, principal identity.Principal, request SubmitTurnRequest, isMainInput bool) (Acceptance, error) {
	prepared, model, selection, err := a.prepareColdIntakeSnapshot(ctx, principal, request)
	if err != nil {
		return Acceptance{}, err
	}
	snapshot, err := a.sandboxCoordinator.EnsurePersonalSandbox(ctx, principal, prepared.WorkspaceID)
	if errors.Is(err, ErrSandboxRecoveryRequired) || snapshot.RecoveryRequired {
		return Acceptance{}, ErrSandboxRecoveryRequired
	}
	if err != nil {
		return Acceptance{}, ErrAgentServerUnavailable
	}
	record, err := buildWakeIntakeRecord(principal.SubjectID, prepared, model, selection, isMainInput, ChannelBotDisplayNameFromContext(ctx), time.Now().UTC())
	if err != nil {
		return Acceptance{}, err
	}
	stored, err := a.wakeStore.InsertIntake(ctx, record)
	if err != nil {
		return Acceptance{}, err
	}
	a.markFailedWakeSourceHandedOff(ctx, request)
	a.notifyWakeWorker()
	return stored.Acceptance, nil
}

func (a *Application) prepareColdIntakeSnapshot(ctx context.Context, principal identity.Principal, request SubmitTurnRequest) (SubmitTurnRequest, ModelLock, AgentSessionSelection, error) {
	ctx = llmgateway.WithWorkspaceModelScope(ctx, request.WorkspaceID)
	assignment, err := a.resolveTurnEmployeeAssignment(ctx, principal, request)
	if err != nil {
		return SubmitTurnRequest{}, ModelLock{}, AgentSessionSelection{}, err
	}
	request.RuntimeID = newConversationRuntime(request, assignment.Root)
	selection, err := a.resolveColdAgentBotSelection(ctx, principal, request)
	if err != nil {
		return SubmitTurnRequest{}, ModelLock{}, AgentSessionSelection{}, err
	}
	if selection.AgentBotID != "" {
		request.AgentBotID = selection.AgentBotID
	}
	model, err := a.lockColdIntakeModel(ctx, principal, request)
	if err != nil {
		return SubmitTurnRequest{}, ModelLock{}, AgentSessionSelection{}, err
	}
	if request.RuntimeID != "" && !runtimeSupportsWorkMode(request.RuntimeID, request.WorkMode) {
		return SubmitTurnRequest{}, ModelLock{}, AgentSessionSelection{}, ErrWorkModeUnsupported
	}
	if request.ConversationID == "" && request.ActionMode == "" {
		request.ActionMode = a.resolveColdIntakeActionMode(ctx, principal.SubjectID, request.WorkspaceID)
	}
	return request, model, selection, nil
}

func (a *Application) resolveColdAgentBotSelection(ctx context.Context, principal identity.Principal, request SubmitTurnRequest) (AgentSessionSelection, error) {
	if request.ConversationID != "" {
		return AgentSessionSelection{}, nil
	}
	agentBotID := request.AgentBotID
	if agentBotID == "" {
		agentBotID = FusionBotAgentID
	}
	if a.agentSessions == nil {
		return AgentSessionSelection{AgentBotID: agentBotID, Revision: 1}, nil
	}
	return a.agentSessions.ResolveAgentSession(ctx, principal, request.WorkspaceID, agentBotID)
}

func (a *Application) lockColdIntakeModel(ctx context.Context, principal identity.Principal, request SubmitTurnRequest) (ModelLock, error) {
	if isSandboxSubscription(request.ModelRef) {
		return pendingWakeSubscriptionModel(principal.SubjectID, *request.ModelRef)
	}
	models := a.executionModels(request.ConversationType)
	if models == nil {
		return ModelLock{}, nil
	}
	model, err := selectColdModelLock(ctx, models, request)
	if err != nil {
		return ModelLock{}, err
	}
	if err = validatePersonalProviderTurnModel(principal, request.ModelRef, model); err != nil {
		return ModelLock{}, err
	}
	if err = validateGroupPersonalModel(ctx, principal.SubjectID, model); err != nil {
		return ModelLock{}, err
	}
	return model, nil
}

// pendingWakeSubscriptionModel 在沙箱尚未唤醒前构造个人订阅占位锁，不回落到平台计费模型；
// 待沙箱就绪由 wake worker 真正转交时再冻结实时的 SubscriptionRevision。
func pendingWakeSubscriptionModel(userID string, ref ModelRef) (ModelLock, error) {
	spec, ok := subscriptionSpecByGateway(ref.GatewayID)
	if !ok || userID == "" || ref.Model == "" {
		return ModelLock{}, ErrSandboxSubscriptionUnavailable
	}
	return ModelLock{
		CredentialUserID: userID,
		GatewayID:        spec.gatewayID,
		ProviderID:       spec.provider,
		ModelID:          ref.Model,
		LogicalModel:     ref.Model,
		Protocol:         spec.protocol,
	}, nil
}

func selectColdModelLock(ctx context.Context, models ModelResolver, request SubmitTurnRequest) (ModelLock, error) {
	if request.ModelRef == nil {
		if request.RuntimeID != "" {
			if locker, ok := models.(runtimeDefaultModelLocker); ok {
				return locker.LockDefaultForRuntime(ctx, request.RuntimeID)
			}
		}
		return models.Lock(ctx)
	}
	modelCtx := ctx
	if llmgateway.IsPersonalProviderGateway(request.ModelRef.GatewayID) {
		modelCtx = llmgateway.WithPersonalProviderModels(ctx)
	}
	if locker, ok := models.(selectedModelLocker); ok {
		return locker.LockModel(modelCtx, *request.ModelRef, request.RuntimeID)
	}
	model, err := models.Lock(ctx)
	if err == nil && request.RuntimeID != "" && !agentruntime.Supports(request.RuntimeID, runnerv1.ModelProtocol(model.Protocol)) {
		return ModelLock{}, ErrInvalid
	}
	return model, err
}

func (a *Application) resolveColdIntakeActionMode(ctx context.Context, userID, workspaceID string) ActionMode {
	if a.actionModes == nil {
		return defaultConversationActionMode(ConversationTypeAgentSession, VersionedActionMode{})
	}
	settings, err := a.actionModes.Settings(ctx, userID, workspaceID, "")
	if err != nil {
		return defaultConversationActionMode(ConversationTypeAgentSession, VersionedActionMode{})
	}
	return defaultConversationActionMode(ConversationTypeAgentSession, settings.UserDefault)
}

func buildWakeIntakeRecord(userID string, request SubmitTurnRequest, model ModelLock, selection AgentSessionSelection, isMainInput bool, channelBotName string, now time.Time) (wakeIntakeRecord, error) {
	intakeID, err := newWakeRecordID("wake-intake-")
	if err != nil {
		return wakeIntakeRecord{}, err
	}
	isNew := request.ConversationID == ""
	conversationID := request.ConversationID
	if isNew {
		if request.wakeConversationID != "" {
			conversationID = request.wakeConversationID
		} else if conversationID, err = newID("chat-"); err != nil {
			return wakeIntakeRecord{}, err
		}
	}
	messageID := request.wakeMessageID
	if messageID == "" {
		if messageID, err = newID("chat-message-"); err != nil {
			return wakeIntakeRecord{}, err
		}
	}
	turnID := StableTurnID(userID, request.WorkspaceID, request.IdempotencyKey, request.ConversationType)
	digest := computeTurnRequestSHA256(StartTurnRequest{
		WorkspaceID: request.WorkspaceID, UserID: userID, ConversationID: conversationID,
		RequestedConversationID: request.ConversationID, CreateConversation: isNew,
		Text: request.Text, AgentBotID: selection.AgentBotID, RetryTurnID: request.RetryTurnID,
		RuntimeID: request.RuntimeID, ConversationType: request.ConversationType,
		AssistantFeature: request.AssistantFeature, WorkMode: request.WorkMode,
		DesignSession: request.DesignSession, QuestionResponse: request.QuestionResponse,
		SkillReferences: request.SkillReferences, Model: model,
		MCPSelection: request.MCPSelection, Thinking: request.Thinking,
		ProjectRole: request.ProjectRole, ProjectID: request.ProjectID,
	})
	acceptance, err := synthesizeWakeAcceptance(userID, conversationID, messageID, turnID, digest, request, model, selection, isNew, now)
	if err != nil {
		return wakeIntakeRecord{}, err
	}
	return wakeIntakeRecord{
		ID: intakeID, UserID: userID, WorkspaceID: request.WorkspaceID, ConversationID: conversationID,
		MessageID: messageID, TurnID: turnID, IdempotencyKey: request.IdempotencyKey, RequestSHA256: digest,
		IsNewConversation: isNew, IsMainInput: isMainInput, Status: wakeIntakePending, Revision: 1,
		NextAttemptAt: now, ChannelBotName: CleanBotDisplayName(channelBotName), Request: sanitizedWakeRequest(request), Acceptance: acceptance, CreatedAt: now, UpdatedAt: now,
	}, nil
}

func synthesizeWakeAcceptance(userID, conversationID, messageID, turnID, digest string, request SubmitTurnRequest, model ModelLock, selection AgentSessionSelection, isNew bool, now time.Time) (Acceptance, error) {
	conversation := Conversation{
		ID: conversationID, UserID: userID, WorkspaceID: request.WorkspaceID,
		ProjectID: request.ProjectID, ProjectRole: request.ProjectRole, Type: request.ConversationType,
		Title: title(request.Text), ActionMode: request.ActionMode, ActionModeRevision: 1,
		AgentBotID: selection.AgentBotID, AgentBotRevision: selection.Revision, RuntimeID: request.RuntimeID,
		CreatedAt: now, UpdatedAt: now,
	}
	if !isNew {
		conversation.Title = ""
	}
	message := Message{
		ID: messageID, ConversationID: conversationID, Role: "user", Text: request.Text,
		CreatedAt: now, TurnID: turnID, SkillReferences: cloneSkillReferences(request.SkillReferences),
	}
	eventData, err := json.Marshal(struct {
		Status            string     `json:"status"`
		ActionMode        ActionMode `json:"actionMode,omitempty"`
		MessageID         string     `json:"messageId"`
		Revision          uint64     `json:"revision"`
		RetrySourceTurnID string     `json:"retrySourceTurnId,omitempty"`
		Message           Message    `json:"message"`
	}{
		Status:            "queued",
		ActionMode:        request.ActionMode,
		MessageID:         messageID,
		Revision:          1,
		RetrySourceTurnID: request.RetryTurnID,
		Message:           message,
	})
	if err != nil {
		return Acceptance{}, ErrInvalid
	}
	turn := Turn{
		ID: turnID, ConversationID: conversationID, WorkspaceID: request.WorkspaceID, UserID: userID,
		MessageID: messageID, RetrySourceTurnID: request.RetryTurnID, RequestSHA256: digest,
		Model: model, DesignSession: cloneDesignSession(request.DesignSession),
		MCPSelection: cloneMCPSelection(request.MCPSelection), Thinking: cloneThinking(request.Thinking),
		WorkMode: request.WorkMode, Status: TurnQueued, Revision: 1, NextEventSequence: 1,
		CreatedAt: now, UpdatedAt: now,
	}
	return Acceptance{
		Conversation: conversation,
		Message:      message,
		Turn:         turn,
		Events:       []Event{{TurnID: turnID, Sequence: 1, Type: EventTurnAccepted, Data: eventData, OccurredAt: now}},
	}, nil
}

func sanitizedWakeRequest(request SubmitTurnRequest) SubmitTurnRequest {
	request.wakeConversationID = ""
	request.wakeMessageID = ""
	request.failedWakeSourceID = ""
	request.bypassSandboxWake = false
	request.verifiedPersonalBrowser = ""
	request.directConsoleUser = ""
	request.scheduledOwner = ""
	request.activePersonalModel = ModelLock{}
	return request
}

func newWakeRecordID(prefix string) (string, error) {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(buf), nil
}
