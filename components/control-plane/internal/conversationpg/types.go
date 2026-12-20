// Package conversationpg 将原沙盒内 agentconversation、groupcontext 与 metadata-archive 迁回控制面 PG + S3，
// 使沙盒彻底零 SQLite，并由控制面通过行锁、LISTEN/NOTIFY 与 S3 transcriptstore 提供多副本唯一权威存储。
package conversationpg

import (
	"encoding/json"
	"errors"
	"time"
)

const (
	// InlinePayloadLimitBytes 超过 64 KiB 的消息/事件载荷自动卸至 S3 transcriptstore，PG 仅保留引用键。
	InlinePayloadLimitBytes = 64 << 10
	// DefaultUserQuotaBytes 单用户工作区 inputs/artifacts 默认总配额（50 GiB）。
	DefaultUserQuotaBytes int64 = 50 << 30
	// EventNotifyChannel 是控制面多副本间广播对话事件增量的 PostgreSQL NOTIFY 通道名。
	EventNotifyChannel = "fusion_ac_events"
)

// CutoverState 表示租户工作区从存量 SQLite 切换至控制面 PG 权威的阶段状态（对应 T3 状态机）。
type CutoverState string

const (
	CutoverPending  CutoverState = "pending"
	CutoverImported CutoverState = "imported"
	CutoverVerified CutoverState = "verified"
	CutoverLive     CutoverState = "live"
)

var (
	// ErrInvalid 表示输入字段、路径或状态值非法。
	ErrInvalid = errors.New("conversationpg: invalid input")
	// ErrNotFound 表示目标会话、轮次、项目或文件记录不存在。
	ErrNotFound = errors.New("conversationpg: record not found")
	// ErrTurnActive 表示该会话已有未终结的活动轮次，多副本行锁拒绝并发准入。
	ErrTurnActive = errors.New("conversationpg: conversation already has an active turn")
	// ErrQuotaExceeded 表示用户工作区 inputs/artifacts 总占用超过配额上限。
	ErrQuotaExceeded = errors.New("conversationpg: workspace artifact quota exceeded")
	// ErrJournalNotReplayed 表示离线导出包仍存在未回放的 session.journal 条目，禁止切流。
	ErrJournalNotReplayed = errors.New("conversationpg: session.journal has un-replayed entries")
	// ErrActiveTurnsUnrecovered 表示离线导出包仍存在未通过 Store.Recover 收敛的在途轮次，禁止切流。
	ErrActiveTurnsUnrecovered = errors.New("conversationpg: active turns must be recovered before cutover")
	// ErrIntegrityMismatch 表示导入后的行数、外键或 SHA-256 摘要校验不通过。
	ErrIntegrityMismatch = errors.New("conversationpg: migration verification mismatch")
)

// CutoverRecord 记录工作区迁移切流的持久化状态与摘要。
type CutoverRecord struct {
	UserID       string       `json:"userId"`
	WorkspaceID  string       `json:"workspaceId"`
	Generation   int64        `json:"generation"`
	SourceSHA256 string       `json:"sourceSha256"`
	State        CutoverState `json:"state"`
	MigratedAt   *time.Time   `json:"migratedAt,omitempty"`
	UpdatedAt    time.Time    `json:"updatedAt"`
}

// Conversation 表示迁回控制面 PG 的单条会话元数据。
type Conversation struct {
	UserID      string          `json:"userId"`
	WorkspaceID string          `json:"workspaceId"`
	ID          string          `json:"id"`
	Document    json.RawMessage `json:"document"`
	Deleted     bool            `json:"deleted"`
	UpdatedAt   time.Time       `json:"updatedAt"`
}

// Message 表示单条会话消息；大体积 Document 自动卸至 S3 BlobKey。
type Message struct {
	UserID         string          `json:"userId"`
	ID             string          `json:"id"`
	ConversationID string          `json:"conversationId"`
	Ordinal        int64           `json:"ordinal"`
	Document       json.RawMessage `json:"document"`
	BlobKey        string          `json:"blobKey,omitempty"`
	CreatedAt      time.Time       `json:"createdAt"`
}

// Turn 表示会话内一次执行轮次，活跃态由多副本行锁互斥保护。
type Turn struct {
	UserID         string          `json:"userId"`
	ID             string          `json:"id"`
	ConversationID string          `json:"conversationId"`
	WorkspaceID    string          `json:"workspaceId"`
	Status         string          `json:"status"`
	Document       json.RawMessage `json:"document"`
	UpdatedAt      time.Time       `json:"updatedAt"`
}

// IsActiveStatus 判断轮次是否处于尚未终结的活动状态。
func IsActiveStatus(status string) bool {
	switch status {
	case "queued", "running", "waiting", "waiting_permission", "waiting_question":
		return true
	default:
		return false
	}
}

// Event 表示轮次流式增量事件；大体积 Payload 自动卸至 S3 BlobKey。
type Event struct {
	UserID         string          `json:"userId"`
	ID             string          `json:"id"`
	ConversationID string          `json:"conversationId"`
	TurnID         string          `json:"turnId,omitempty"`
	Seq            int64           `json:"seq"`
	Kind           string          `json:"kind"`
	Payload        json.RawMessage `json:"payload"`
	BlobKey        string          `json:"blobKey,omitempty"`
	CreatedAt      time.Time       `json:"createdAt"`
}

// Project 表示工作区项目元数据。
type Project struct {
	UserID      string          `json:"userId"`
	WorkspaceID string          `json:"workspaceId"`
	ID          string          `json:"id"`
	Document    json.RawMessage `json:"document"`
	Archived    bool            `json:"archived"`
	UpdatedAt   time.Time       `json:"updatedAt"`
}

// ProjectThread 表示保留在工作台内 git worktree 的项目线程元数据。
type ProjectThread struct {
	UserID         string          `json:"userId"`
	WorkspaceID    string          `json:"workspaceId"`
	ID             string          `json:"id"`
	ProjectID      string          `json:"projectId"`
	WorktreeBranch string          `json:"worktreeBranch,omitempty"`
	Document       json.RawMessage `json:"document"`
	UpdatedAt      time.Time       `json:"updatedAt"`
}

// GroupProjection 表示迁回 PG 的群聊上下文投影（取代沙盒 groupchats/projection.sqlite）。
type GroupProjection struct {
	UserID       string          `json:"userId"`
	ConsumerID   string          `json:"consumerId"`
	GroupID      string          `json:"groupId"`
	TopicID      string          `json:"topicId"`
	Generation   string          `json:"generation"`
	Revision     int64           `json:"revision"`
	AppliedSeq   int64           `json:"appliedSeq"`
	SnapshotJSON json.RawMessage `json:"snapshotJson"`
	UpdatedAt    time.Time       `json:"updatedAt"`
}

// ArchivedMetadata 表示迁回 PG 的会话归档记录（取代沙盒 metadata-archive.sqlite3）。
type ArchivedMetadata struct {
	UserID     string          `json:"userId"`
	Kind       string          `json:"kind"`
	Identity   string          `json:"identity"`
	Payload    json.RawMessage `json:"payload"`
	ArchivedAt time.Time       `json:"archivedAt"`
}

// WorkspaceArtifact 表示 S3 权威托管的 inputs/ 或 artifacts/ 文件索引（免唤醒沙箱直传直下）。
type WorkspaceArtifact struct {
	UserID      string    `json:"userId"`
	WorkspaceID string    `json:"workspaceId"`
	Area        string    `json:"area"`
	RelPath     string    `json:"relPath"`
	S3Key       string    `json:"s3Key"`
	SHA256      string    `json:"sha256"`
	SizeBytes   int64     `json:"sizeBytes"`
	ContentType string    `json:"contentType"`
	CreatedAt   time.Time `json:"createdAt"`
}

// AuxiliaryRecord 表示挂接在 ac_auxiliary_records 上的会话附属状态（如提案、幂等键、问题记录）。
type AuxiliaryRecord struct {
	UserID      string          `json:"userId"`
	WorkspaceID string          `json:"workspaceId"`
	TableKind   string          `json:"tableKind"`
	RecordID    string          `json:"recordId"`
	ParentID    string          `json:"parentId,omitempty"`
	Document    json.RawMessage `json:"document"`
	UpdatedAt   time.Time       `json:"updatedAt"`
}

// ConversationStatusSummary 聚合工作区下各会话的活跃轮次、等待/审批状态与最近一轮状态。
type ConversationStatusSummary struct {
	ConversationID       string
	ActiveTurnCount      int
	RunningTurnCount     int
	QueuedTurnCount      int
	WaitingInputCount    int
	WaitingApprovalCount int
	PendingProposalCount int
	LastTurnStatus       string
}
