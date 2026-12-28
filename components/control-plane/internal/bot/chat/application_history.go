package workspaceagent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// GetConversationPage 保持完整读取相同的所有者及Workspace权限边界，只改变读取窗口。
func (a *Application) GetConversationPage(ctx context.Context, principal identity.Principal, workspace, id string, query api.HistoryQuery) (ConversationDetail, error) {
	workspace = strings.TrimSpace(workspace)
	if principal.SubjectID == "" || !principal.CanAccessWorkspace(workspace) {
		return ConversationDetail{}, ErrForbidden
	}
	allowOverlay := query.Before == nil && query.MessageID == "" && query.TurnID == ""
	detail, err := a.getConversationWithFallback(ctx, principal, workspace, id, allowOverlay, func() (ConversationDetail, error) {
		return a.turns.GetConversationPage(ctx, principal.SubjectID, workspace, id, query)
	})
	if err != nil {
		return ConversationDetail{}, err
	}
	if detail.HistoryObservations != nil {
		return a.projectHistoryObservations(ctx, principal, detail)
	}
	detail.BuiltinEmployees = builtinEmployeeObservations(principal, detail.Conversation, detail.Turns)
	if detail.ContextUsage == nil {
		detail.ContextUsage = latestContextUsage(detail)
	}
	if detail.History == nil || detail.History.EventsComplete {
		detail.RuntimeUsage, err = a.runtimeUsage(ctx, principal, detail)
	}
	return detail, err
}

// projectHistoryObservations 复用原用量权限投影，内部冻结来源不进入浏览器响应。
// 历史页没有元数据证据时保持未知；有version=1证据时与完整读取使用相同撤权规则。
func (a *Application) projectHistoryObservations(ctx context.Context, principal identity.Principal, detail ConversationDetail) (ConversationDetail, error) {
	observations := detail.HistoryObservations
	detail.HistoryObservations = nil
	if observations.Version != 1 {
		return ConversationDetail{}, ErrInvalid
	}
	evidence := ConversationDetail{Conversation: detail.Conversation}
	if err := convertLocal(observations.Events, &evidence.Events); err != nil {
		return ConversationDetail{}, err
	}
	if err := convertLocal(observations.Turns, &evidence.Turns); err != nil {
		return ConversationDetail{}, err
	}
	detail.BuiltinEmployees = builtinEmployeeObservations(principal, detail.Conversation, append(evidence.Turns, detail.Turns...))
	if observations.ContextUsage != nil {
		if err := convertLocal(observations.ContextUsage, &detail.ContextUsage); err != nil {
			return ConversationDetail{}, err
		}
	}
	var err error
	detail.RuntimeUsage, err = a.runtimeUsage(ctx, principal, evidence)
	return detail, err
}

// GetConversationEventHistory 只读已授权会话的固定历史，不确认或推进实时消费水位。
func (a *Application) GetConversationEventHistory(ctx context.Context, principal identity.Principal, workspace, id string, query api.EventHistoryQuery) (api.EventHistoryPage, error) {
	workspace = strings.TrimSpace(workspace)
	if principal.SubjectID == "" || !principal.CanAccessWorkspace(workspace) {
		return api.EventHistoryPage{}, ErrForbidden
	}
	return a.turns.GetConversationEventHistory(ctx, principal.SubjectID, workspace, id, query)
}

// PrepareConversation creates the owner-scoped empty Agent Session used by a
// user-initiated collaboration launch. It never locks a model, records a
// message, creates a Turn, or starts an Agent process.
func (a *Application) PrepareConversation(ctx context.Context, principal identity.Principal, request PrepareConversationRequest) (ConversationDetail, error) {
	ctx, closeScope := withSubmitTurnScopes(ctx)
	defer closeScope()
	if err := a.validatePrepareConversationRequest(principal, &request); err != nil {
		return ConversationDetail{}, err
	}
	if err := a.resolvePrepareConversationBindings(ctx, principal, &request); err != nil {
		return ConversationDetail{}, err
	}
	digest := sha256.Sum256([]byte(principal.SubjectID + "\x00" + request.WorkspaceID + "\x00" + request.IdempotencyKey))
	conversationID := "chat-prepared-" + hex.EncodeToString(digest[:16])
	existing, existingErr := a.turns.GetConversationState(ctx, principal.SubjectID, request.WorkspaceID, conversationID)
	if existingErr == nil {
		return a.replayPreparedConversation(ctx, principal, request, existing)
	}
	if !errors.Is(existingErr, ErrNotFound) {
		return ConversationDetail{}, existingErr
	}
	return a.createPreparedConversation(ctx, principal, request, conversationID)
}

func (a *Application) validatePrepareConversationRequest(principal identity.Principal, request *PrepareConversationRequest) error {
	request.WorkspaceID = strings.TrimSpace(request.WorkspaceID)
	request.IdempotencyKey = strings.TrimSpace(request.IdempotencyKey)
	request.RuntimeID = strings.TrimSpace(request.RuntimeID)
	request.ActionMode = ActionMode(strings.TrimSpace(string(request.ActionMode)))
	if a == nil || principal.SubjectID == "" || !principal.CanAccessWorkspace(request.WorkspaceID) {
		return ErrForbidden
	}
	if err := validatePrepareConversationFields(request); err != nil {
		return err
	}
	return a.validatePrepareConversationCapability(request)
}

func validatePrepareConversationFields(request *PrepareConversationRequest) error {
	if (request.RuntimeID != "" && !validAgentRuntime(request.RuntimeID)) || (request.ActionMode != "" && !ValidActionMode(request.ActionMode)) {
		return ErrInvalid
	}
	if request.WorkspaceID == "" || request.IdempotencyKey == "" || len(request.IdempotencyKey) > 200 {
		return ErrInvalid
	}
	return nil
}

func (a *Application) validatePrepareConversationCapability(request *PrepareConversationRequest) error {
	if a.agentSessions == nil || a.workspace == nil || a.turns == nil {
		return ErrCapabilityUnavailable
	}
	if request.LocalCLI != nil {
		return ErrAgentServerUnavailable
	}
	return nil
}

func (a *Application) replayPreparedConversation(ctx context.Context, principal identity.Principal, request PrepareConversationRequest, existing ConversationDetail) (ConversationDetail, error) {
	if !matchesPreparedConversationReplay(existing.Conversation, principal.SubjectID, request) {
		return ConversationDetail{}, ErrConflict
	}
	if roleErr := a.matchesPreparedProjectRole(ctx, principal, request.ProjectRole, existing.Conversation); roleErr != nil {
		return ConversationDetail{}, roleErr
	}
	if request.ActionMode != "" {
		resolvedMode, modeErr := a.resolvePreparedActionMode(ctx, principal, request)
		if modeErr != nil {
			return ConversationDetail{}, modeErr
		}
		if resolvedMode != existing.Conversation.ActionMode {
			return ConversationDetail{}, ErrConflict
		}
	}
	if err := a.startBoundRepositoryClones(ctx, principal, request.WorkspaceID, "", existing.Conversation.ID, existing.Conversation.Repositories); err != nil {
		return ConversationDetail{}, err
	}
	a.upsertConversationDirectoryBestEffort(ctx, principal.SubjectID, request.WorkspaceID, []Conversation{existing.Conversation})
	return existing, nil
}

func (a *Application) createPreparedConversation(ctx context.Context, principal identity.Principal, request PrepareConversationRequest, conversationID string) (ConversationDetail, error) {
	if request.RuntimeID == "" {
		request.RuntimeID = DefaultMainAgentRuntime
	}
	selection, err := a.agentSessions.ResolveAgentSession(ctx, principal, request.WorkspaceID, "assistant")
	if err != nil {
		return ConversationDetail{}, err
	}
	if selection.AgentBotID == "" || selection.Revision == 0 {
		return ConversationDetail{}, ErrInvalid
	}
	actionMode, err := a.resolvePreparedActionMode(ctx, principal, request)
	if err != nil {
		return ConversationDetail{}, err
	}
	binding, err := a.prepareProjectWorkspace(ctx, principal, request.WorkspaceID, conversationID, request.ProjectID)
	if err != nil {
		return ConversationDetail{}, err
	}
	if binding.EnvironmentGeneration == 0 {
		return ConversationDetail{}, ErrInvalid
	}
	now := time.Now().UTC()
	prepared := Conversation{
		ID: conversationID, UserID: principal.SubjectID, WorkspaceID: request.WorkspaceID, Type: ConversationTypeAgentSession, ProjectRole: request.ProjectRole, ProjectID: request.ProjectID,
		Repositories: request.Repositories, LocalDirectories: request.LocalDirectories, Title: "新会话", ActionMode: actionMode, ActionModeRevision: 1, AgentBotID: selection.AgentBotID, AgentBotRevision: selection.Revision,
		EnvironmentGeneration: binding.EnvironmentGeneration, RuntimeID: request.RuntimeID, CreatedAt: now, UpdatedAt: now,
	}
	return a.finalizePreparedConversation(ctx, principal, request.WorkspaceID, conversationID, prepared)
}

func (a *Application) finalizePreparedConversation(ctx context.Context, principal identity.Principal, workspaceID, conversationID string, prepared Conversation) (ConversationDetail, error) {
	conversation, err := a.turns.PrepareConversation(ctx, prepared)
	if err != nil {
		return ConversationDetail{}, err
	}
	if conversation.ID != conversationID {
		return a.GetConversation(ctx, principal, workspaceID, conversation.ID)
	}
	if err = a.startBoundRepositoryClones(ctx, principal, workspaceID, "", conversation.ID, conversation.Repositories); err != nil {
		return ConversationDetail{}, err
	}
	a.upsertConversationDirectoryBestEffort(ctx, principal.SubjectID, workspaceID, []Conversation{conversation})
	return ConversationDetail{Conversation: conversation, Messages: []Message{}, Turns: []Turn{}, Events: []Event{}}, nil
}

func (a *Application) resolvePreparedActionMode(ctx context.Context, principal identity.Principal, request PrepareConversationRequest) (ActionMode, error) {
	if a.actionModes == nil {
		if request.ActionMode != "" {
			return request.ActionMode, nil
		}
		return defaultConversationActionMode(ConversationTypeAgentSession, VersionedActionMode{}), nil
	}
	settings, err := a.actionModes.Settings(ctx, principal.SubjectID, request.WorkspaceID, "")
	if err != nil {
		return "", err
	}
	requested := request.ActionMode
	if requested == "" {
		requested = defaultConversationActionMode(ConversationTypeAgentSession, settings.UserDefault)
	}
	return EffectiveActionMode(requested, settings.WorkspaceMaximum.Mode), nil
}

func (a *Application) resolvePrepareConversationBindings(ctx context.Context, principal identity.Principal, request *PrepareConversationRequest) error {
	if !validConversationProjectRole(request.ProjectRole, request.ProjectID) || request.ProjectID != "" && (len(request.Repositories) > 0 || len(request.LocalDirectories) > 0) {
		return ErrInvalid
	}
	bindings, err := a.resolveRepositoryBindings(ctx, principal, request.Repositories)
	if err != nil {
		return err
	}
	request.Repositories = bindings
	localDirs, err := a.resolveLocalDirectoryBindings(ctx, principal, request.LocalDirectories)
	if err != nil {
		return err
	}
	request.LocalDirectories = localDirs
	return nil
}

func normalizeAndValidateSubmitTurn(principal identity.Principal, request *SubmitTurnRequest) (bool, string, error) {
	if request.UserThreadContinuation && (principal.IsService() || request.ThreadSourceTurnID != "") {
		return false, "", ErrForbidden
	}
	workModeExplicit := request.WorkMode != ""
	normalizeSubmitTurnStrings(request)
	requestedConversationID := request.ConversationID
	if request.ConversationType == "" {
		request.ConversationType = ConversationTypeAgentSession
	}
	if request.WorkMode == "" {
		request.WorkMode = WorkModeDefault
	}
	if principal.SubjectID == "" || !principal.CanAccessWorkspace(request.WorkspaceID) {
		return false, "", ErrForbidden
	}
	if err := validateSubmitTurnFields(request); err != nil {
		return false, "", err
	}
	return workModeExplicit, requestedConversationID, nil
}

func normalizeSubmitTurnStrings(request *SubmitTurnRequest) {
	request.ProjectID = strings.TrimSpace(request.ProjectID)
	request.WorkspaceID = strings.TrimSpace(request.WorkspaceID)
	request.ConversationID = strings.TrimSpace(request.ConversationID)
	request.RetryTurnID = strings.TrimSpace(request.RetryTurnID)
	request.Text = strings.TrimSpace(request.Text)
	request.IdempotencyKey = strings.TrimSpace(request.IdempotencyKey)
	request.ProfileID = strings.TrimSpace(request.ProfileID)
	request.AgentBotID = strings.TrimSpace(request.AgentBotID)
	request.RuntimeID = strings.TrimSpace(request.RuntimeID)
	request.ReferencedMessageID = strings.TrimSpace(request.ReferencedMessageID)
	request.AssistantFeature = AssistantFeature(strings.TrimSpace(string(request.AssistantFeature)))
	request.QuestionResponse = normalizeQuestionResponse(request.QuestionResponse)
}

func validateSubmitTurnFields(request *SubmitTurnRequest) error {
	if err := validateSubmitTurnCapabilities(request); err != nil {
		return err
	}
	if err := validateSubmitTurnModes(request); err != nil {
		return err
	}
	return validateSubmitTurnModelRef(request)
}

func validateSubmitTurnCapabilities(request *SubmitTurnRequest) error {
	if !validThinking(request.Thinking) || !validQuestionResponse(request.QuestionResponse) {
		return ErrInvalid
	}
	if request.IdempotencyKey == "" || (request.QuestionResponse == nil && request.Text == "") {
		return ErrInvalid
	}
	if request.ConversationType != ConversationTypeAgentSession && hasAgentSessionOnlyCapabilities(request) {
		return ErrInvalid
	}
	return nil
}

func hasAgentSessionOnlyCapabilities(request *SubmitTurnRequest) bool {
	return request.MCPSelection != nil || request.Thinking != nil || len(request.SkillReferences) > 0
}

func validateSubmitTurnModes(request *SubmitTurnRequest) error {
	if err := validateSubmitTurnModeFlags(request); err != nil {
		return err
	}
	return validateSubmitTurnTargetScope(request)
}

func validateSubmitTurnModeFlags(request *SubmitTurnRequest) error {
	if !ValidConversationType(request.ConversationType) {
		return ErrInvalid
	}
	if request.ActionMode != "" && !ValidActionMode(request.ActionMode) {
		return ErrInvalid
	}
	if request.WorkMode != "" && !ValidWorkMode(request.WorkMode) {
		return ErrInvalid
	}
	if request.WorkMode == WorkModePlan && request.ConversationType != ConversationTypeAgentSession {
		return ErrInvalid
	}
	return nil
}

func validateSubmitTurnTargetScope(request *SubmitTurnRequest) error {
	if request.RuntimeID != "" && (!nativeSessionType(request.ConversationType) || !validAgentRuntime(request.RuntimeID)) {
		return ErrInvalid
	}
	if !validConversationProjectRole(request.ProjectRole, request.ProjectID) {
		return ErrInvalid
	}
	if request.ProjectID != "" && request.ConversationType != ConversationTypeAgentSession {
		return ErrInvalid
	}
	if request.AssistantFeature != "" && (request.ConversationType != ConversationTypeAssistantChat || !ValidAssistantFeature(request.AssistantFeature)) {
		return ErrInvalid
	}
	return nil
}

func validateSubmitTurnModelRef(request *SubmitTurnRequest) error {
	if request.ModelRef == nil {
		return nil
	}
	request.ModelRef.GatewayID = strings.TrimSpace(request.ModelRef.GatewayID)
	request.ModelRef.Model = strings.TrimSpace(request.ModelRef.Model)
	if request.ConversationType != ConversationTypeAgentSession || request.ModelRef.Model == "" || (request.ModelSource != PersonalChatModelSource && request.ModelRef.GatewayID == "") {
		return ErrInvalid
	}
	return nil
}

func (a *Application) GetActionModeSettings(ctx context.Context, principal identity.Principal, workspaceID, conversationID string) (ActionModeSettings, error) {
	workspaceID = strings.TrimSpace(workspaceID)
	if a == nil || a.actionModes == nil || principal.SubjectID == "" || !principal.CanAccessWorkspace(workspaceID) {
		return ActionModeSettings{}, ErrForbidden
	}
	settings, err := a.actionModes.Settings(ctx, principal.SubjectID, workspaceID, conversationID)
	if err != nil && conversationID != "" && a.canFallbackColdActionMode(ctx, principal, workspaceID, conversationID, err) {
		return a.actionModes.Settings(ctx, principal.SubjectID, workspaceID, "")
	}
	return settings, err
}

func (a *Application) UpdateActionMode(ctx context.Context, principal identity.Principal, request UpdateActionModeRequest) (ActionModeSettings, error) {
	request.WorkspaceID = strings.TrimSpace(request.WorkspaceID)
	if a == nil || a.actionModes == nil || principal.SubjectID == "" || !principal.CanAccessWorkspace(request.WorkspaceID) {
		return ActionModeSettings{}, ErrForbidden
	}
	if request.Scope == ActionModeScopeWorkspaceMaximum && !canManageActionModeWorkspace(principal, request.WorkspaceID) {
		return ActionModeSettings{}, ErrForbidden
	}
	return a.actionModes.Update(ctx, principal.SubjectID, request)
}
