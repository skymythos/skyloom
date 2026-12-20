package agentconversationv1

// LearningSource 是本地已完成 Turn 的待整理引用；不携带聊天正文。
type LearningSource struct {
	WorkspaceID    string `json:"workspaceId"`
	ConversationID string `json:"conversationId"`
	TurnID         string `json:"turnId"`
	ProjectID      string `json:"projectId,omitempty"`
}
