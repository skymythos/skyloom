package agentconversationv1

const ProjectWorkRecallOperation = "project.work.recall"
const ProjectWorkRecallTextLimit = 1200
const ProjectWorkRecallPageLimit = 12

// ProjectWorkRecallRequest 是内部只读分页合同；身份来自 Request 和 Runner owner。
// 目录按 Thread ID 续读；正文按消息身份和 Unicode 字符偏移续读，不返回事件日志。
// SourceTurnID 由控制面持久派发补充历史来源，Runner 仍验证它属于同一项目主会话。
type ProjectWorkRecallRequest struct {
	SourceMessageID      string `json:"sourceMessageId,omitempty"`
	ParentConversationID string `json:"parentConversationId"`
	ThreadID             string `json:"threadId,omitempty"`
	Query                string `json:"query,omitempty"`
	AfterThreadID        string `json:"afterThreadId,omitempty"`
	Limit                int    `json:"limit"`
	BeforeMessageID      string `json:"beforeMessageId,omitempty"`
	MessageID            string `json:"messageId,omitempty"`
	TextOffset           int    `json:"textOffset,omitempty"`
	ReadSource           bool   `json:"readSource,omitempty"`
	SourceTurnID         string `json:"sourceTurnId,omitempty"`
	MetadataOnly         bool   `json:"metadataOnly,omitempty"`
}

// ProjectWorkRecallThread 只投影工作元数据，不能携带冻结记忆、模型配置或聊天正文。
type ProjectWorkRecallThread struct {
	SourceMessageID      string             `json:"sourceMessageId,omitempty"`
	ID                   string             `json:"id"`
	UserID               string             `json:"userId"`
	WorkspaceID          string             `json:"workspaceId"`
	ProjectID            string             `json:"projectId"`
	ParentConversationID string             `json:"parentConversationId"`
	Kind                 string             `json:"kind,omitempty"`
	WorkItemID           string             `json:"workItemId,omitempty"`
	OperationRevision    uint64             `json:"operationRevision,omitempty"`
	RequirementsRevision uint64             `json:"requirementsRevision,omitempty"`
	ExecutionGeneration  uint64             `json:"executionGeneration,omitempty"`
	Title                string             `json:"title"`
	Objective            string             `json:"objective"`
	State                ThreadState        `json:"state"`
	ReviewStatus         ThreadReviewStatus `json:"reviewStatus,omitempty"`
	ReviewNote           string             `json:"reviewNote,omitempty"`
	Archived             bool               `json:"archived"`
	SourceTurnID         string             `json:"sourceTurnId,omitempty"`
	Revision             uint64             `json:"revision"`
	ProjectRevision      uint64             `json:"projectRevision"`
	AcceptanceCriteria   []string           `json:"acceptanceCriteria"`
	CriteriaTruncated    bool               `json:"criteriaTruncated"`
	LatestDeliveryID     string             `json:"latestDeliveryId,omitempty"`
	LastTurnStatus       string             `json:"lastTurnStatus,omitempty"`
	ActiveTurnCount      int                `json:"activeTurnCount"`
}

type ProjectWorkRecallMessage struct {
	ID             string `json:"id"`
	ConversationID string `json:"conversationId"`
	TurnID         string `json:"turnId,omitempty"`
	Role           string `json:"role"`
	Text           string `json:"text"`
	TextOffset     int    `json:"textOffset"`
	TextTruncated  bool   `json:"textTruncated"`
	NextTextOffset int    `json:"nextTextOffset,omitempty"`
}

type ProjectWorkRecallSource struct {
	Origin          string                     `json:"origin,omitempty"`
	TurnID          string                     `json:"turnId,omitempty"`
	Status          string                     `json:"status"`
	Messages        []ProjectWorkRecallMessage `json:"messages"`
	BeforeMessageID string                     `json:"beforeMessageId,omitempty"`
}

// ProjectWorkRecallResponse 的窗口在 SQLite 查询中裁剪；大小不随历史事件数量增长。
type ProjectWorkRecallResponse struct {
	Items           []ProjectWorkRecallThread  `json:"items"`
	NextThreadID    string                     `json:"nextThreadId,omitempty"`
	Work            *ProjectWorkRecallThread   `json:"work,omitempty"`
	Messages        []ProjectWorkRecallMessage `json:"messages"`
	BeforeMessageID string                     `json:"beforeMessageId,omitempty"`
	Source          *ProjectWorkRecallSource   `json:"source,omitempty"`
	Message         *ProjectWorkRecallMessage  `json:"message,omitempty"`
}
