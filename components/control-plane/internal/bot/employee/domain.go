// Package employee 保存长期员工身份和当前配置；执行与经验正文仍归原领域。
package employee

import (
	"context"
	"errors"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

var (
	ErrInvalid             = errors.New("invalid employee request")
	ErrForbidden           = errors.New("employee access forbidden")
	ErrNotFound            = errors.New("employee not found")
	ErrRevisionConflict    = errors.New("employee revision conflict")
	ErrIdempotencyConflict = errors.New("employee idempotency payload conflict")
	ErrUnavailable         = errors.New("employee dependency unavailable")
	ErrNotReady            = errors.New("employee not ready")
	ErrReadOnly            = errors.New("employee definition read only")
)

type Kind string

// ErrPersonalCredentialRequired 要求配置个人模型 Key，不能作为暂时故障自动重试。
var ErrPersonalCredentialRequired = errors.New("employee personal credential required")

// ErrSourceRuntimeUnavailable 表示来源会话所在的个人运行环境暂不可用。
var ErrSourceRuntimeUnavailable = errors.New("employee source runtime unavailable")

// PersonalSandboxSource 标识依赖个人 Sandbox 运行环境的来源类别。
const PersonalSandboxSource = "personal_sandbox"

const (
	Root         Kind = "root"
	Professional Kind = "professional"
)

type Lifecycle string

const (
	Active  Lifecycle = "active"
	Retired Lifecycle = "retired"
)

type ReadinessState string

const (
	Preparing   ReadinessState = "preparing"
	Ready       ReadinessState = "ready"
	Blocked     ReadinessState = "blocked"
	Unavailable ReadinessState = "unavailable"
)

type ExecutionReference struct {
	AssetID   string `json:"assetId"`
	ReleaseID string `json:"releaseId"`
	Version   string `json:"version"`
	Digest    string `json:"digest"`
}

// Configuration 是员工当前可编辑的执行定义；修改只影响后续执行。
type Configuration struct {
	MCPToolPolicies  map[string]map[string]string `json:"mcpToolPolicies,omitempty"`
	Responsibility   string                       `json:"responsibility"`
	Instructions     string                       `json:"instructions"`
	Capabilities     []CapabilityRef              `json:"capabilities"`
	DefaultModel     *ModelRef                    `json:"defaultModel,omitempty"`
	Roles            []string                     `json:"roles,omitempty"`
	KnowledgeBaseIDs []string                     `json:"knowledgeBaseIds,omitempty"`
}

type ModelRef struct {
	GatewayID string `json:"gatewayId"`
	Model     string `json:"model"`
}

// Instance 保存长期员工身份和当前配置；经验与执行快照由原领域保存。
// AuthoringWorkspaceID 表示定义归属的 Workspace；为空时退回 owner 私有。
// ReadOnly 用于直接雇佣的实例：owner 可运行、退休和复制，但不能修改定义。
type Instance struct {
	EmployeeID            string         `json:"employeeId"`
	OwnerUserID           string         `json:"ownerUserId"`
	Kind                  Kind           `json:"kind"`
	DisplayName           string         `json:"displayName"`
	AvatarPreset          string         `json:"avatarPreset,omitempty"`
	Lifecycle             Lifecycle      `json:"lifecycle"`
	Revision              uint64         `json:"revision"`
	Configuration         *Configuration `json:"configuration,omitempty"`
	TemplateID            string         `json:"templateId,omitempty"`
	FormationRef          string         `json:"formationRef,omitempty"`
	FormationKey          string         `json:"-"`
	AuthoringWorkspaceID  string         `json:"authoringWorkspaceId,omitempty"`
	AuthorUserID          string         `json:"authorUserId,omitempty"`
	LastEditorUserID      string         `json:"lastEditorUserId,omitempty"`
	ReadOnly              bool           `json:"readOnly"`
	SourceEmployeeID      string         `json:"sourceEmployeeId,omitempty"`
	SourceAssetID         string         `json:"sourceAssetId,omitempty"`
	SourceVersion         string         `json:"sourceVersion,omitempty"`
	SourceWorkspaceID     string         `json:"sourceWorkspaceId,omitempty"`
	ShareAssetID          string         `json:"shareAssetId,omitempty"`
	ShareVersion          string         `json:"shareVersion,omitempty"`
	ShareEmployeeRevision uint64         `json:"shareEmployeeRevision,omitempty"`
	CreatedAt             time.Time      `json:"createdAt"`
	UpdatedAt             time.Time      `json:"updatedAt"`
}
type ExecutionScope struct {
	WorkspaceID  string `json:"workspaceId,omitempty"`
	ProjectID    string `json:"projectId,omitempty"`
	AudienceKind string `json:"audienceKind,omitempty"`
	AudienceID   string `json:"audienceId,omitempty"`
}
type CapabilityRef struct {
	AssetID        string `json:"assetId,omitempty"`
	Kind           string `json:"kind"`
	Name           string `json:"name"`
	Version        string `json:"version"`
	Digest         string `json:"digest"`
	CredentialMode string `json:"credentialMode,omitempty"`
}
type TemplateDescriptor struct {
	TemplateID        string
	DisplayName       string
	AvatarPreset      string
	SourceWorkspaceID string
	SourceVersion     string
	Configuration     Configuration
}
type Readiness struct {
	State              ReadinessState `json:"state"`
	Reasons            []string       `json:"reasons"`
	CapabilityRevision string         `json:"capabilityRevision,omitempty"`
	ProfileRevision    uint64         `json:"profileRevision,omitempty"`
}
type View struct {
	AgentAuthorUserID    string `json:"agentAuthorUserId,omitempty"`
	CanTrain             bool   `json:"canTrain"`
	CanMaintain          bool   `json:"canMaintain"`
	CanCopy              bool   `json:"canCopy"`
	ShareUpdateAvailable bool   `json:"shareUpdateAvailable"`
	Instance
	Readiness      Readiness `json:"readiness"`
	Responsibility string    `json:"responsibility,omitempty"`
}

// TemplateResolver 在雇用时核对模板当前权限，并返回可独立复制的配置。
type TemplateResolver interface {
	ResolveTemplate(context.Context, iam.Principal, string, ExecutionScope) (TemplateDescriptor, error)
}

// CheckReadiness 只返回当前真实能力/Profile 检查结果，不由员工是否存在推导 ready。
type ReadinessResolver interface {
	CheckReadiness(context.Context, iam.Principal, Instance, ExecutionScope) (Readiness, error)
}

// ExecutionPreparer 为本人当前授权的员工补齐缺失的执行配置，再返回真实就绪状态。
// 仅雇佣和实际使用调用；目录 Get/List 继续只读检查，不隐式修改已有配置。
type ExecutionPreparer interface {
	PrepareExecution(context.Context, iam.Principal, Instance, ExecutionScope) (Readiness, error)
}

type HireRequest struct {
	TemplateID  string `json:"templateId"`
	DisplayName string `json:"displayName,omitempty"`
	ExecutionScope
}

// CopyRequest 将可见员工复制为当前 Workspace 下的新定义；必须重新命名，且不改写来源实例。
type CopyRequest struct {
	SourceEmployeeID string `json:"sourceEmployeeId"`
	DisplayName      string `json:"displayName"`
	ExecutionScope
}

// ShareRequest 由用户确认共享范围，版本由服务端根据 Market 现有 release 自动选择。
type ShareRequest struct {
	EmployeeID       string `json:"employeeId"`
	ExpectedRevision uint64 `json:"expectedRevision"`
	Scope            string `json:"scope"`
	Notes            string `json:"notes,omitempty"`
	ExecutionScope
}

type ShareResult struct {
	AssetID   string `json:"assetId"`
	ReleaseID string `json:"releaseId"`
	Version   string `json:"version"`
}

// ShareView 返回共享后的员工状态和自动选定的 Market release。
type ShareView struct {
	Employee View `json:"employee"`
	ShareResult
}

// SharePublisher 把员工当前定义发布为 Market Agent；重复内容返回现有 release。
type SharePublisher interface {
	ShareEmployee(context.Context, iam.Principal, Instance, ShareRequest) (ShareResult, error)
}

// CurrentDefinitionPublisher 在配置命令成功时同步员工所属 Workspace 的当前可用定义。
// 首次保存默认为 Workspace；已有定义沿用当前可见性，重试不创建第二份资产。
type CurrentDefinitionPublisher interface {
	SaveEmployeeDefinition(context.Context, iam.Principal, Instance) (ShareResult, error)
}

// ShareStore 只更新共享元数据，不推进员工配置 revision；否则共享会无谓地让培养基线失效。
type ShareStore interface {
	SaveShare(context.Context, string, string, string, string, uint64, uint64, string) error
}

// LearningCopier 把调用者可见的来源员工工作与经验冻结到新员工。
// 实现方逐项重新鉴权并保留来源引用，来源员工记录不可改写；未装配时复制必须失败，不能静默丢数据。
type LearningCopier interface {
	CopyLearning(context.Context, iam.Principal, string, string) error
}
type LifecycleRequest struct {
	EmployeeID       string `json:"employeeId"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

// ListRequest 的 Kind 为空时返回全部类别；root 和 professional 在计数及分页前过滤。
type ListRequest struct {
	ExecutionScope
	Page      int
	Size      int
	Lifecycle Lifecycle
	Kind      Kind
}
type Page struct {
	Items []View `json:"items"`
	Total int    `json:"total"`
}

// Transaction 由存储实现保证同 owner 的命令与 CAS 原子提交；回调失败必须整体回滚。
type Store interface {
	Transaction(context.Context, string, func(Transaction) error) error
	Get(context.Context, string, string) (Instance, error)
	List(context.Context, string, ListRequest) ([]Instance, int, error)
}

// VisibleStore 在不改变既有 Store 合同的前提下提供 Workspace 共享定义的读取。
// 可见范围只含调用者自己的实例，以及 professional.authoring_workspace_id 在可访问 Workspace 内的定义；
// 直接雇佣实例始终留在 owner 私有范围。
type VisibleStore interface {
	GetVisible(context.Context, string, []string, string) (Instance, error)
	ListVisible(context.Context, string, []string, ListRequest) ([]Instance, int, error)
}
type CommandReceipt struct {
	Action      string
	Fingerprint string
	Result      Instance
}
type Transaction interface {
	Get(string) (Instance, error)
	FindRoot() (Instance, error)
	FindFormation(string) (Instance, error)
	Save(Instance) error
	Receipt(string) (CommandReceipt, error)
	SaveReceipt(string, CommandReceipt) error
}

// SetAvatarRequest 用员工修订号保护头像更新；空预设恢复按员工身份生成的默认头像。
type SetAvatarRequest struct {
	EmployeeID       string `json:"employeeId"`
	ExpectedRevision uint64 `json:"expectedRevision"`
	AvatarPreset     string `json:"avatarPreset"`
}
