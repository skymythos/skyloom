package agentconversationv1

import "time"

// RepositoryBinding 保存仓库身份与连接器引用，不保存 Token 或带凭据的 URL。
// Directory 是系统生成的项目或会话 repositories/ 下的相对目录。
// DirectoryName 是可选的单叶目录别名；空值使用 Git basename，显式填写默认名也归一化为空。
type RepositoryBinding struct {
	ConnectorID   string `json:"connectorId"`
	RepositoryURL string `json:"repositoryUrl"`
	Provider      string `json:"provider,omitempty"`
	FullName      string `json:"fullName,omitempty"`
	Directory     string `json:"directory,omitempty"`
	DirectoryName string `json:"directoryName,omitempty"`
}

// LocalDirectoryBinding 保存用户在轻量云电脑下绑定的本机 local-connector 授权目录，
// 与云端克隆仓库（RepositoryBinding）独立存储，不触发云端 Git clone。
type LocalDirectoryBinding struct {
	ID     string `json:"id,omitempty"`
	Path   string `json:"path"`
	Label  string `json:"label,omitempty"`
	Branch string `json:"branch,omitempty"`
}

// Project 是一个用户在 Workspace 内的长期工作目录绑定。
// RootPath 是 Runtime 应使用的规范绝对路径；存储合同只保存绑定，不创建或删除目录。
type Project struct {
	Repositories         []RepositoryBinding     `json:"repositories,omitempty"`
	LocalDirectories     []LocalDirectoryBinding `json:"localDirectories,omitempty"`
	DetachedRepositories []string                `json:"detachedRepositories,omitempty"`
	Kind                 string                  `json:"kind,omitempty"`
	MainConversationID   string                  `json:"mainConversationId,omitempty"`
	ID                   string                  `json:"id"`
	UserID               string                  `json:"userId"`
	WorkspaceID          string                  `json:"workspaceId"`
	Name                 string                  `json:"name"`
	RootPath             string                  `json:"rootPath"`
	Instructions         string                  `json:"instructions,omitempty"`
	Revision             uint64                  `json:"revision"`
	PurgeState           string                  `json:"purgeState,omitempty"`
	PurgeError           string                  `json:"purgeError,omitempty"`
	Archived             bool                    `json:"archived"`
	CreatedAt            time.Time               `json:"createdAt"`
	UpdatedAt            time.Time               `json:"updatedAt"`
}

type ProjectRepositoryAssociation struct {
	RepositoryPath   string `json:"repositoryPath"`
	Associated       bool   `json:"associated"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

// ProjectMemory 是项目范围内可独立版本化的事实或经验。
// SourceConversationID 与 SourceTurnID 保留提炼来源；Content 不能由原始历史全文替代。
type ProjectMemory struct {
	SourceKind           string `json:"sourceKind,omitempty"`
	SourceURI            string `json:"sourceUri,omitempty"`
	ID                   string `json:"id"`
	ProjectID            string `json:"projectId"`
	Title                string `json:"title"`
	Content              string `json:"content"`
	SourceConversationID string `json:"sourceConversationId"`
	SourceTurnID         string `json:"sourceTurnId"`
	// SourceStatus 是查询投影：manual、available 或 unavailable，不作为持久化输入。
	SourceStatus string     `json:"sourceStatus"`
	Revision     uint64     `json:"revision"`
	Disabled     bool       `json:"disabled"`
	CreatedAt    time.Time  `json:"createdAt"`
	UpdatedAt    time.Time  `json:"updatedAt"`
	DeletedAt    *time.Time `json:"deletedAt,omitempty"`
}

// ProjectContext 返回下一轮原生请求需要的项目说明和有效记忆快照。
type ProjectContext struct {
	Project  Project         `json:"project"`
	Memories []ProjectMemory `json:"memories"`
}

// ProjectMemoryRecallRequest 是 Agent 内部按需检索项目记忆的有界查询。
// ExactTitle 与 ExactContent 必须同时提供，用于写入前的精确去重。
type ProjectMemoryRecallRequest struct {
	Query        string `json:"query,omitempty"`
	ExactTitle   string `json:"exactTitle,omitempty"`
	ExactContent string `json:"exactContent,omitempty"`
}

// ProjectPurgeRequest 要求调用者再次确认当前项目名称；版本与命令身份在 Request 中。
type ProjectPurgeRequest struct {
	ConfirmName string `json:"confirmName"`
}

// ProjectPurgeResult 的 Purged 仅在全部清理完成后为真；NotStarted 只证明首次意图事务已回滚。
// 两者都为假不能被当成安全解除准入的证据，网络失败也不能据此猜测清理未开始。
type ProjectPurgeResult struct {
	ProjectID       string   `json:"projectId"`
	ConversationIDs []string `json:"conversationIds,omitempty"`
	Purged          bool     `json:"purged"`
	NotStarted      bool     `json:"notStarted,omitempty"`
	Reason          string   `json:"reason,omitempty"`
}
