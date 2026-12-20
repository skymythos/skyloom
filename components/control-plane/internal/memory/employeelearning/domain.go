// Package employeelearning 将经验正文委托统一分层记忆 Store，来源与培养回执保存在 PostgreSQL。
// 原始聊天正文仅在当前授权的提炼调用中读取，不写入 PG 或此处的证据记录。
package employeelearning

import (
	"context"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
)

type Source struct {
	DiagnosticExecutionID  string `json:"diagnosticExecutionId,omitempty"`
	DiagnosticDelegationID string `json:"diagnosticDelegationId,omitempty"`
	WorkNodeID             string `json:"workNodeId,omitempty"`
	Attempt                int    `json:"attempt,omitempty"`
	Generation             int    `json:"generation,omitempty"`
	TaskSnapshotGeneration int    `json:"taskSnapshotGeneration,omitempty"`
	TaskID                 string `json:"taskId,omitempty"`
	DelegationID           string `json:"delegationId,omitempty"`
	WorkspaceID            string `json:"workspaceId"`
	ProjectID              string `json:"projectId,omitempty"`
	ConversationID         string `json:"conversationId"`
	TurnID                 string `json:"turnId"`
	AudienceKind           string `json:"audienceKind,omitempty"`
	AudienceID             string `json:"audienceId,omitempty"`
}
type Evidence struct {
	Executable      *employee.ExecutableMethod `json:"executable,omitempty"`
	Fingerprint     string                     `json:"fingerprint"`
	WorkAssociation string                     `json:"workAssociation"`
	ID              string                     `json:"id"`
	EmployeeID      string                     `json:"employeeId"`
	WorkID          string                     `json:"workId"`
	Source          Source                     `json:"source"`
	Outcome         string                     `json:"outcome"`
	TestsExecuted   bool                       `json:"testsExecuted"`
	CapturedAt      time.Time                  `json:"capturedAt"`
}

// ResolvedSource 由真实会话/执行权威生成，不能由浏览器提交 outcome 或已验证状态。
type ResolvedSource struct {
	Unconfirmed                                         bool                       `json:"unconfirmed,omitempty"`
	OccurredAt                                          time.Time                  `json:"occurredAt,omitzero"`
	Executable                                          *employee.ExecutableMethod `json:"executable,omitempty"`
	EmployeeID                                          string                     `json:"employeeId,omitempty"`
	WorkID, Outcome, Text                               string
	TestsExecuted                                       bool
	WorkAssociation                                     string
	Title, SourceTitle, SourceUserName, SourceMessageID string `json:"-"`
}
type Sources interface {
	Resolve(context.Context, iam.Principal, Source) (ResolvedSource, error)
}

// SourceCatalog 扫描当前获授权历史引用；正文仍由 Resolve 每次重新鉴权后临时读取。
type SourceCatalog interface {
	HistoricalSources(context.Context, iam.Principal, string, string, string, string, int) (SourcePage, error)
}
type AssignedSource struct {
	EmployeeID string `json:"employeeId"`
	Source     Source `json:"source"`
}
type SourcePage struct {
	Items       []AssignedSource `json:"items"`
	NextCursor  string           `json:"nextCursor,omitempty"`
	HasMore     bool             `json:"hasMore"`
	Unavailable []string         `json:"unavailable,omitempty"`
}
type ExperienceRef struct {
	EmployeeID   string `json:"employeeId"`
	EntryID      string `json:"entryId"`
	Revision     uint64 `json:"revision"`
	WorkspaceID  string `json:"workspaceId,omitempty"`
	ProjectID    string `json:"projectId,omitempty"`
	AudienceKind string `json:"audienceKind,omitempty"`
	AudienceID   string `json:"audienceId,omitempty"`
	Generalized  bool   `json:"generalized,omitempty"`
}
type Coverage struct {
	SourcesScanned  int      `json:"sourcesScanned"`
	SourcesCaptured int      `json:"sourcesCaptured"`
	ScanComplete    bool     `json:"scanComplete"`
	Unavailable     []string `json:"unavailable,omitempty"`
}
type Employees interface {
	Get(context.Context, iam.Principal, string, employee.ExecutionScope) (employee.View, error)
	EnsureRoot(context.Context, iam.Principal) (employee.Instance, error)
}

// DiagnosticValidation 保留实际采用时的版本；后续读取以当前权限和真人反馈重新核验。
type DiagnosticValidation struct {
	EmployeeID    string   `json:"employeeId"`
	EntryID       string   `json:"entryId"`
	EntryRevision uint64   `json:"entryRevision"`
	Evidence      Evidence `json:"evidence"`
}

type StoredExperience struct {
	persisted              *StoredExperience
	DiagnosticValidations  []DiagnosticValidation `json:"diagnosticValidations,omitempty"`
	LastCommandID          string                 `json:"lastCommandId,omitempty"`
	LastCommandFingerprint string                 `json:"lastCommandFingerprint,omitempty"`
	Experience             employee.Experience    `json:"experience"`
	Sources                []Source               `json:"sources"`
	ValidationWorks        []string               `json:"validationWorks,omitempty"`
	Excluded               bool                   `json:"excluded"`
}
type FormRequest struct {
	Training                 bool            `json:"training,omitempty"`
	ExpectedEmployeeRevision uint64          `json:"expectedEmployeeRevision,omitempty"`
	RequireConfirmation      bool            `json:"requireConfirmation,omitempty"`
	ExperienceRefs           []ExperienceRef `json:"experienceRefs,omitempty"`
	Plan                     *FormationPlan  `json:"-"`
	EmployeeID               string          `json:"employeeId"`
	WorkspaceID              string          `json:"workspaceId"`
	ProjectID                string          `json:"projectId,omitempty"`
	Name                     string          `json:"name"`
	Intent                   string          `json:"intent"`
	ExperienceIDs            []string        `json:"experienceIds,omitempty"`
	SourceWorkspaceID        string          `json:"sourceWorkspaceId,omitempty"`
	SourceProjectID          string          `json:"sourceProjectId,omitempty"`
	Automatic                bool            `json:"-"`
	OutputKind               string          `json:"-"`
}
type Artifact struct {
	Configuration *employee.Configuration `json:"configuration,omitempty"`
	IsDraft       bool                    `json:"isDraft,omitempty"`
	MethodKey     string                  `json:"methodKey,omitempty"`
	Kind          string                  `json:"kind"`
	ID            string                  `json:"id"`
	Name          string                  `json:"name"`
	Version       string                  `json:"version"`
	Digest        string                  `json:"digest"`
	ReleaseID     string                  `json:"releaseId,omitempty"`
}
type Formation struct {
	TrainingTarget      *TrainingTarget                 `json:"trainingTarget,omitempty"`
	Confirmed           bool                            `json:"confirmed"`
	Stage               string                          `json:"stage,omitempty"`
	ConfirmCommandID    string                          `json:"confirmCommandId,omitempty"`
	ConfirmFingerprint  string                          `json:"confirmFingerprint,omitempty"`
	SourceDetails       []FormationSource               `json:"-"`
	Plan                *FormationPlan                  `json:"plan,omitempty"`
	ID                  string                          `json:"id"`
	EmployeeID          string                          `json:"employeeId"`
	Request             FormRequest                     `json:"request"`
	Fingerprint         string                          `json:"fingerprint"`
	State               string                          `json:"state"`
	Revision            uint64                          `json:"revision"`
	ExperienceIDs       []string                        `json:"experienceIds"`
	ExperienceRevisions map[string]uint64               `json:"experienceRevisions"`
	ExperienceRefs      []ExperienceRef                 `json:"experienceRefs,omitempty"`
	Coverage            Coverage                        `json:"coverage"`
	Automatic           bool                            `json:"automatic"`
	OutputKind          string                          `json:"outputKind"`
	AssetScope          string                          `json:"assetScope,omitempty"`
	RetryCommandID      string                          `json:"retryCommandId,omitempty"`
	RetryFingerprint    string                          `json:"retryFingerprint,omitempty"`
	SourceCursor        string                          `json:"sourceCursor,omitempty"`
	Drafts              []personalmemory.CandidateDraft `json:"drafts,omitempty"`
	LeaseUntil          *time.Time                      `json:"leaseUntil,omitempty"`
	Artifacts           []Artifact                      `json:"artifacts"`
	FormedEmployeeID    string                          `json:"formedEmployeeId,omitempty"`
	EmployeeConfigured  bool                            `json:"employeeConfigured"`
	FailureCode         string                          `json:"failureCode,omitempty"`
	UpdatedAt           time.Time                       `json:"updatedAt"`
}

// Publisher 必须以 formationID 返回原固定产物；同 ID 不同内容冲突。
// Skill 发布与 Role/员工创建独立，局部完成可从回执继续。
type Publisher interface {
	Skill(context.Context, iam.Principal, Formation, []employee.Experience) (Artifact, error)
	Role(context.Context, iam.Principal, Formation, []employee.Experience, Artifact) (Artifact, error)
	Hire(context.Context, iam.Principal, Formation, Artifact) (string, error)
}
