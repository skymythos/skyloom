package workspaceagent

import (
	"context"
	"encoding/json"
	"strings"
)

// ActionMode controls platform mutation policy and native Agent Session modes.
// Automatic uses native bypass; platform IAM and mandatory policy still apply.
type ActionMode string

const (
	ActionModeConfirmEach   ActionMode = "confirm_each"
	ActionModeSmartApproval ActionMode = "smart_approval"
	ActionModeAutomatic     ActionMode = "automatic"
)

const ActionPolicyRevision = "agent-action-policy.v1"

type ActionModeScope string

const (
	ActionModeScopeUserDefault      ActionModeScope = "user_default"
	ActionModeScopeConversation     ActionModeScope = "conversation"
	ActionModeScopeWorkspaceMaximum ActionModeScope = "workspace_maximum"
)

type VersionedActionMode struct {
	Mode     ActionMode `json:"mode"`
	Revision uint64     `json:"revision"`
}

type ActionModeSettings struct {
	UserDefault        VersionedActionMode  `json:"userDefault"`
	Conversation       *VersionedActionMode `json:"conversation,omitempty"`
	WorkspaceMaximum   VersionedActionMode  `json:"workspaceMaximum"`
	RequestedMode      ActionMode           `json:"requestedMode"`
	EffectiveMode      ActionMode           `json:"effectiveMode"`
	LimitedByWorkspace bool                 `json:"limitedByWorkspace"`
	PolicyRevision     string               `json:"policyRevision"`
}

type UpdateActionModeRequest struct {
	WorkspaceID      string          `json:"workspaceId"`
	ConversationID   string          `json:"conversationId,omitempty"`
	Scope            ActionModeScope `json:"scope"`
	Mode             ActionMode      `json:"mode"`
	ExpectedRevision uint64          `json:"expectedRevision"`
}

type ActionModeRepository interface {
	GetTurnActionMode(context.Context, string, string, string, string) (ActionMode, error)
	GetConversationBinding(context.Context, string, string) (Conversation, error)
	GetUserActionMode(context.Context, string) (VersionedActionMode, error)
	UpdateUserActionMode(context.Context, string, ActionMode, uint64) (VersionedActionMode, error)
	GetWorkspaceActionMode(context.Context, string) (VersionedActionMode, error)
	UpdateWorkspaceActionMode(context.Context, string, ActionMode, uint64) (VersionedActionMode, error)
	UpdateConversationActionMode(context.Context, string, string, string, ActionMode, uint64) (Conversation, error)
}

type ActionModeService struct{ repository ActionModeRepository }

func NewActionModeService(repository ActionModeRepository) (*ActionModeService, error) {
	if repository == nil {
		return nil, ErrInvalid
	}
	return &ActionModeService{repository: repository}, nil
}

func ValidActionMode(mode ActionMode) bool {
	return mode == ActionModeConfirmEach || mode == ActionModeSmartApproval || mode == ActionModeAutomatic
}

// Revision zero means no user preference has been saved. Only new native Agent
// sessions default to bypass; saved preferences and existing bindings win.
func defaultConversationActionMode(kind ConversationType, preference VersionedActionMode) ActionMode {
	if preference.Revision > 0 && ValidActionMode(preference.Mode) {
		return preference.Mode
	}
	if nativeSessionType(kind) {
		return ActionModeAutomatic
	}
	return ActionModeSmartApproval
}

func EffectiveActionMode(requested, maximum ActionMode) ActionMode {
	if !ValidActionMode(requested) {
		requested = ActionModeSmartApproval
	}
	if !ValidActionMode(maximum) {
		maximum = ActionModeAutomatic
	}
	if actionModeRank(requested) <= actionModeRank(maximum) {
		return requested
	}
	return maximum
}

func actionModeRank(mode ActionMode) int {
	switch mode {
	case ActionModeConfirmEach:
		return 0
	case ActionModeSmartApproval:
		return 1
	case ActionModeAutomatic:
		return 2
	default:
		return 1
	}
}

func (s *ActionModeService) Settings(ctx context.Context, userID, workspaceID, conversationID string) (ActionModeSettings, error) {
	userID, workspaceID, conversationID = strings.TrimSpace(userID), strings.TrimSpace(workspaceID), strings.TrimSpace(conversationID)
	if userID == "" || workspaceID == "" {
		return ActionModeSettings{}, ErrInvalid
	}
	userDefault, err := s.repository.GetUserActionMode(ctx, userID)
	if err != nil {
		return ActionModeSettings{}, err
	}
	maximum, err := s.repository.GetWorkspaceActionMode(ctx, workspaceID)
	if err != nil {
		return ActionModeSettings{}, err
	}
	requested := userDefault.Mode
	var conversation *VersionedActionMode
	if conversationID != "" {
		binding, bindingErr := s.conversation(ctx, userID, workspaceID, conversationID)
		if bindingErr != nil {
			return ActionModeSettings{}, bindingErr
		}
		if !ValidActionMode(binding.ActionMode) {
			binding.ActionMode = ActionModeSmartApproval
		}
		if binding.ActionModeRevision == 0 {
			binding.ActionModeRevision = 1
		}
		value := VersionedActionMode{Mode: binding.ActionMode, Revision: binding.ActionModeRevision}
		conversation, requested = &value, value.Mode
	}
	effective := EffectiveActionMode(requested, maximum.Mode)
	return ActionModeSettings{UserDefault: userDefault, Conversation: conversation, WorkspaceMaximum: maximum, RequestedMode: requested, EffectiveMode: effective, LimitedByWorkspace: effective != requested, PolicyRevision: ActionPolicyRevision}, nil
}

// SettingsForTurn 将已接受轮次的模式作为权限上限；后续消息或设置只能收紧该轮权限。
// 旧轮次没有模式快照时沿用当前策略，读取失败则拒绝执行。
func (s *ActionModeService) SettingsForTurn(ctx context.Context, userID, workspaceID, conversationID, turnID string) (ActionModeSettings, error) {
	settings, err := s.Settings(ctx, userID, workspaceID, conversationID)
	if err != nil {
		return ActionModeSettings{}, err
	}
	mode, err := s.repository.GetTurnActionMode(ctx, userID, workspaceID, conversationID, turnID)
	if err != nil {
		return ActionModeSettings{}, err
	}
	if mode != "" {
		settings.RequestedMode = mode
		settings.EffectiveMode = EffectiveActionMode(mode, settings.EffectiveMode)
		settings.LimitedByWorkspace = EffectiveActionMode(mode, settings.WorkspaceMaximum.Mode) != mode
	}
	return settings, nil
}

func acceptanceActionMode(acceptance Acceptance) ActionMode {
	for _, event := range acceptance.Events {
		if mode := acceptedActionMode(event); mode != "" {
			return mode
		}
	}
	return acceptance.Conversation.ActionMode
}

func acceptedActionMode(event Event) ActionMode {
	var payload struct {
		ActionMode ActionMode `json:"actionMode"`
	}
	if event.Type == EventTurnAccepted && json.Unmarshal(event.Data, &payload) == nil && ValidActionMode(payload.ActionMode) {
		return payload.ActionMode
	}
	return ""
}

func freezeAcceptedActionMode(event Event, mode ActionMode) Event {
	var payload map[string]json.RawMessage
	if json.Unmarshal(event.Data, &payload) != nil || payload == nil {
		return event
	}
	payload["actionMode"], _ = json.Marshal(mode)
	event.Data, _ = json.Marshal(payload)
	return event
}

func (s *ActionModeService) Update(ctx context.Context, userID string, request UpdateActionModeRequest) (ActionModeSettings, error) {
	userID, request.WorkspaceID, request.ConversationID = strings.TrimSpace(userID), strings.TrimSpace(request.WorkspaceID), strings.TrimSpace(request.ConversationID)
	if userID == "" || request.WorkspaceID == "" || !ValidActionMode(request.Mode) {
		return ActionModeSettings{}, ErrInvalid
	}
	switch request.Scope {
	case ActionModeScopeUserDefault:
		if request.ConversationID != "" {
			return ActionModeSettings{}, ErrInvalid
		}
		if _, err := s.repository.UpdateUserActionMode(ctx, userID, request.Mode, request.ExpectedRevision); err != nil {
			return ActionModeSettings{}, err
		}
	case ActionModeScopeConversation:
		if request.ConversationID == "" || request.ExpectedRevision == 0 {
			return ActionModeSettings{}, ErrInvalid
		}
		if _, err := s.repository.UpdateConversationActionMode(ctx, userID, request.WorkspaceID, request.ConversationID, request.Mode, request.ExpectedRevision); err != nil {
			return ActionModeSettings{}, err
		}
	case ActionModeScopeWorkspaceMaximum:
		if request.ConversationID != "" {
			return ActionModeSettings{}, ErrInvalid
		}
		if _, err := s.repository.UpdateWorkspaceActionMode(ctx, request.WorkspaceID, request.Mode, request.ExpectedRevision); err != nil {
			return ActionModeSettings{}, err
		}
	default:
		return ActionModeSettings{}, ErrInvalid
	}
	return s.Settings(ctx, userID, request.WorkspaceID, request.ConversationID)
}

func (s *ActionModeService) conversation(ctx context.Context, userID, workspaceID, conversationID string) (Conversation, error) {
	conversation, err := s.repository.GetConversationBinding(ctx, userID, conversationID)
	if err != nil {
		return Conversation{}, err
	}
	if conversation.WorkspaceID != workspaceID {
		return Conversation{}, ErrWorkspaceMismatch
	}
	return conversation, nil
}
