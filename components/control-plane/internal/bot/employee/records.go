package employee

import (
	"context"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type Experience struct {
	// PrivateSource 由学习服务按权威来源计算，只用于内部共享校验。
	PrivateSource bool              `json:"-"`
	Executable    *ExecutableMethod `json:"executable,omitempty"`
	ID            string            `json:"id"`
	EmployeeID    string            `json:"employeeId"`
	Title         string            `json:"title"`
	Kind          string            `json:"kind"`
	State         string            `json:"state"`
	Revision      uint64            `json:"revision"`
	WorkspaceID   string            `json:"workspaceId,omitempty"`
	ProjectID     string            `json:"projectId,omitempty"`
	AudienceKind  string            `json:"audienceKind,omitempty"`
	AudienceID    string            `json:"audienceId,omitempty"`
	Generalized   bool              `json:"generalized,omitempty"`
	EvidenceIDs   []string          `json:"evidenceIds"`
	Content       string            `json:"content,omitempty"`
	UpdatedAt     time.Time         `json:"updatedAt"`
}
type ExperiencePage struct {
	Items              []Experience `json:"items"`
	NextCursor         string       `json:"nextCursor"`
	HasMore            bool         `json:"hasMore"`
	UnavailableSources []string     `json:"unavailableSources,omitempty"`
}
type ExperienceHistoryEntry struct {
	ID        string    `json:"id"`
	Revision  uint64    `json:"revision"`
	Content   *string   `json:"content"`
	Event     string    `json:"event"`
	UpdatedAt time.Time `json:"updatedAt"`
}
type ExperienceHistoryPage struct {
	Items      []ExperienceHistoryEntry `json:"items"`
	NextCursor string                   `json:"nextCursor"`
}
type ExperienceQuery struct {
	Query      string
	Scope      string
	EmployeeID string
	EntryID    string
	ExecutionScope
	Kind   string
	State  string
	Size   int
	Cursor string
}
type CorrectExperienceRequest struct {
	EmployeeID       string `json:"employeeId"`
	EntryID          string `json:"entryId"`
	ExpectedRevision uint64 `json:"expectedRevision"`
	Title            string `json:"title"`
	Content          string `json:"content"`
	ExecutionScope
}
type ExcludeExperienceRequest struct {
	EmployeeID       string `json:"employeeId"`
	EntryID          string `json:"entryId"`
	SourceRef        string `json:"sourceRef,omitempty"`
	ExpectedRevision uint64 `json:"expectedRevision"`
	ExecutionScope
}

// LearningPort 在文件域再次核对 owner/employee、Scope 和每项来源当前授权；不能信任浏览器目录或 PG 投影。
// 未装配时 HTTP 返回 unavailable，不能用成功空列表掩盖缺口。
type LearningPort interface {
	Experience(context.Context, iam.Principal, ExperienceQuery) (ExperiencePage, error)
	ExperienceHistory(context.Context, iam.Principal, ExperienceQuery) (ExperienceHistoryPage, error)
	CorrectExperience(context.Context, iam.Principal, string, CorrectExperienceRequest) (Experience, error)
	ExcludeExperience(context.Context, iam.Principal, string, ExcludeExperienceRequest) (Experience, error)
}
type WorkRecord struct {
	Title                  string    `json:"title,omitempty"`
	SourceTitle            string    `json:"sourceTitle,omitempty"`
	SourceUserName         string    `json:"sourceUserName,omitempty"`
	SourceMessageID        string    `json:"sourceMessageId,omitempty"`
	DiagnosticExecutionID  string    `json:"diagnosticExecutionId,omitempty"`
	DiagnosticDelegationID string    `json:"diagnosticDelegationId,omitempty"`
	EvidenceID             string    `json:"evidenceId,omitempty"`
	DelegationID           string    `json:"delegationId,omitempty"`
	WorkID                 string    `json:"workId"`
	TaskID                 string    `json:"taskId,omitempty"`
	WorkspaceID            string    `json:"workspaceId"`
	ConversationID         string    `json:"conversationId"`
	TurnID                 string    `json:"turnId"`
	Outcome                string    `json:"outcome"`
	AudienceKind           string    `json:"audienceKind,omitempty"`
	AudienceID             string    `json:"audienceId,omitempty"`
	UpdatedAt              time.Time `json:"updatedAt"`
}
type WorkRecordsPage struct {
	Items              []WorkRecord `json:"items"`
	Total              int          `json:"total"`
	UnavailableSources []string     `json:"unavailableSources,omitempty"`
}
type WorkRecordsQuery struct {
	EmployeeID string
	ExecutionScope
	Page int
	Size int
}
type WorkRecordsPort interface {
	WorkRecords(context.Context, iam.Principal, WorkRecordsQuery) (WorkRecordsPage, error)
}
