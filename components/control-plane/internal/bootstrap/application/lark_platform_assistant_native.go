package application

import (
	"context"
	"errors"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	botchannel "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func legacyAssistantInFlight(turn *botchannel.AssistantTurn) bool {
	if turn == nil {
		return false
	}
	switch turn.State {
	case "running", "confirmation_required", "executing", "reporting":
		return true
	default:
		return false
	}
}

func nativePlatformSession(session botchannel.Session) bool {
	return session.Mode == larkModeFusionBot || session.Mode == larkModeAssistant && !session.Group
}

func (backend *larkPlatformBackend) submitNativeAssistant(ctx context.Context, session botchannel.Session, principal iam.Principal, input botchannel.Input) (botchannel.Result, error) {
	if session.WorkspaceID == "" {
		candidates := larkAccessibleWorkspaceIDs(principal)
		if len(candidates) != 1 {
			return backend.selectWorkspace(session, principal, nil)
		}
		session.WorkspaceID = candidates[0]
	}
	session.AssistantTurn, session.PlatformAuthority, session.History = nil, nil, nil
	return backend.submitWorkspaceTurn(ctx, session, principal, input, "")
}

// 默认私聊只复用本人无项目、无员工、无开发机的原生会话；旧 AssistantChat 从新会话开始。
func (backend *larkPlatformBackend) prepareNativeAssistant(ctx context.Context, session botchannel.Session, principal iam.Principal, retryID string) (botchannel.Session, error) {
	if backend.WorkspaceAgent == nil {
		return session, errLarkPlatformBackendInvalid
	}
	if session.ConversationID != "" {
		keep, err := backend.keepNativeAssistantConversation(ctx, session, principal, retryID)
		if err != nil {
			return session, err
		}
		if !keep {
			session.ConversationID, session.RuntimeID, session.LastExecution = "", "", nil
		}
	}
	session.ProjectID, session.MachineID, session.EnvironmentID, session.TargetID = "", "", "", ""
	session.AssistantTurn, session.PlatformAuthority, session.History = nil, nil, nil
	return session, nil
}

func (backend *larkPlatformBackend) keepNativeAssistantConversation(ctx context.Context, session botchannel.Session, principal iam.Principal, retryID string) (bool, error) {
	detail, err := backend.WorkspaceAgent.GetConversation(ctx, principal, session.WorkspaceID, session.ConversationID)
	if err == nil {
		if defaultNativeConversation(detail, principal.SubjectID) {
			return true, nil
		}
		if retryID != "" {
			return false, workspaceagent.ErrConflict
		}
		return false, nil
	}
	if retryID != "" || (!errors.Is(err, workspaceagent.ErrAgentServerUnavailable) && !errors.Is(err, workspaceagent.ErrSandboxWaking)) {
		return false, err
	}
	return backend.keepColdNativeConversation(ctx, session, principal, err)
}

func (backend *larkPlatformBackend) keepColdNativeConversation(ctx context.Context, session botchannel.Session, principal iam.Principal, originErr error) (bool, error) {
	items, listErr := backend.WorkspaceAgent.ListPersonalConversations(ctx, principal, session.WorkspaceID, workspaceagent.ConversationTypeAgentSession)
	if listErr != nil {
		return false, originErr
	}
	for _, item := range items {
		if item.ID == session.ConversationID {
			return defaultNativeBinding(item, principal.SubjectID), nil
		}
	}
	return false, nil
}

func defaultNativeBinding(c workspaceagent.Conversation, userID string) bool {
	return c.Type == workspaceagent.ConversationTypeAgentSession && c.AgentBotID == "assistant" && c.UserID == userID && c.ProjectID == "" && c.MachineID == "" && c.ThreadID == ""
}

func defaultNativeConversation(detail workspaceagent.ConversationDetail, userID string) bool {
	if !defaultNativeBinding(detail.Conversation, userID) {
		return false
	}
	for _, turn := range detail.Turns {
		if turn.Instructions == nil {
			continue
		}
		for _, source := range turn.Instructions.Sources {
			if source.Kind == "employee_assignment" {
				return false
			}
		}
	}
	return true
}
