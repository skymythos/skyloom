package workspaceagent

import (
	"slices"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func conversationToAPI(in Conversation) api.Conversation {
	return api.Conversation{
		ProjectRole:              in.ProjectRole,
		Repositories:             slices.Clone(in.Repositories),
		LocalDirectories:         slices.Clone(in.LocalDirectories),
		MachineID:                in.MachineID,
		CLIProfileID:             in.CLIProfileID,
		ExecutionProfileRevision: in.ExecutionProfileRevision,
		RunningTurnCount:         in.RunningTurnCount,
		LastTurnStatus:           in.LastTurnStatus,
		ExecutionState:           in.ExecutionState,
		ProjectID:                in.ProjectID,
		ThreadID:                 in.ThreadID,
		ParentConversationID:     in.ParentConversationID,
		ParentMessageID:          in.ParentMessageID,
		ContextStartAt:           cloneLocalTimePtr(in.ContextStartAt),
		ID:                       in.ID,
		UserID:                   in.UserID,
		WorkspaceID:              in.WorkspaceID,
		Type:                     string(in.Type),
		Title:                    in.Title,
		ActionMode:               string(in.ActionMode),
		ActionModeRevision:       in.ActionModeRevision,
		AgentBotID:               in.AgentBotID,
		AgentBotRevision:         in.AgentBotRevision,
		EnvironmentGeneration:    in.EnvironmentGeneration,
		RuntimeID:                in.RuntimeID,
		Archived:                 in.Archived,
		LastMessagePreview:       in.LastMessagePreview,
		CreatedAt:                in.CreatedAt,
		UpdatedAt:                in.UpdatedAt,
	}
}

func conversationFromAPI(in api.Conversation) Conversation {
	return Conversation{
		ProjectRole:              in.ProjectRole,
		Repositories:             slices.Clone(in.Repositories),
		LocalDirectories:         slices.Clone(in.LocalDirectories),
		MachineID:                in.MachineID,
		CLIProfileID:             in.CLIProfileID,
		ExecutionProfileRevision: in.ExecutionProfileRevision,
		RunningTurnCount:         in.RunningTurnCount,
		LastTurnStatus:           in.LastTurnStatus,
		ExecutionState:           in.ExecutionState,
		ProjectID:                in.ProjectID,
		ThreadID:                 in.ThreadID,
		ParentConversationID:     in.ParentConversationID,
		ParentMessageID:          in.ParentMessageID,
		ContextStartAt:           cloneLocalTimePtr(in.ContextStartAt),
		ID:                       in.ID,
		UserID:                   in.UserID,
		WorkspaceID:              in.WorkspaceID,
		Type:                     ConversationType(in.Type),
		Title:                    in.Title,
		ActionMode:               ActionMode(in.ActionMode),
		ActionModeRevision:       in.ActionModeRevision,
		AgentBotID:               in.AgentBotID,
		AgentBotRevision:         in.AgentBotRevision,
		EnvironmentGeneration:    in.EnvironmentGeneration,
		RuntimeID:                in.RuntimeID,
		Archived:                 in.Archived,
		LastMessagePreview:       in.LastMessagePreview,
		CreatedAt:                in.CreatedAt,
		UpdatedAt:                in.UpdatedAt,
	}
}
