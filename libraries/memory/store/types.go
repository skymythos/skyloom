// Package store 定义 Fusion 记忆体系的可插拔存储 SPI、分层 Markdown 契约与词法分词工具。
package store

import (
	"errors"
	"strings"
	"time"
)

var (
	// ErrNotFound 表示目标记忆文档或交付记录不存在。
	ErrNotFound = errors.New("memory not found")
	// ErrConflict 表示文档版本 CAS 冲突或重复幂等键内容摘要不一致。
	ErrConflict = errors.New("memory revision conflict")
	// ErrForbidden 表示调用作用域越权或包含保留字段篡改。
	ErrForbidden = errors.New("memory scope forbidden")
	// ErrInvalid 表示记忆请求参数、路径或正文不符合契约。
	ErrInvalid = errors.New("invalid memory request")
	// ErrUnavailable 表示底层记忆存储驱动暂不可用。
	ErrUnavailable = errors.New("memory store unavailable")
)

// Level 表示记忆在虚拟文件树中的分层级别。
type Level uint8

const (
	// LevelCore 表示 L0 核心常驻与目录层（MEMORY.md）。
	LevelCore Level = 0
	// LevelTopic 表示 L1 专题与方法文档层（topics/*.md、methods/*.md）。
	LevelTopic Level = 1
	// LevelEpisode 表示 L2 原始观察流水层（episodes/...）。
	LevelEpisode Level = 2
)

// MemoryType 区分长期指示、实体事实与可复用操作方法。
type MemoryType string

const (
	// TypeInstruction 表示长期铁律、偏好或明确指示。
	TypeInstruction MemoryType = "instruction"
	// TypeFact 表示项目约定、背景或实体事实。
	TypeFact MemoryType = "fact"
	// TypeMethod 表示员工与自动化的结构化操作方法。
	TypeMethod MemoryType = "method"
)

// Status 表示记忆文档的生命周期状态。
type Status string

const (
	// StatusPending 表示自动抽取待内容校验的初始门禁态。
	StatusPending Status = "pending"
	// StatusActive 表示可正常检索和注入的激活态。
	StatusActive Status = "active"
	// StatusSuperseded 表示已被新版替代、保留追溯指针的历史态。
	StatusSuperseded Status = "superseded"
	// StatusCompacted 表示 L2 已被消费沉淀至 L1 的完成态。
	StatusCompacted Status = "compacted"
	// StatusArchived 表示长期零召回自动归档、退出热索引的状态。
	StatusArchived Status = "archived"
	// StatusDeleted 表示已逻辑删除的终态。
	StatusDeleted Status = "deleted"
)

// ReviewState 表示自动化或共享高危域的人工审阅状态。
type ReviewState string

const (
	// ReviewNone 表示无需独立审阅流程的普通域。
	ReviewNone ReviewState = ""
	// ReviewCandidate 表示待管理员审阅确认的候选态。
	ReviewCandidate ReviewState = "candidate"
	// ReviewApproved 表示已人工审阅通过、允许生产召回的状态。
	ReviewApproved ReviewState = "approved"
	// ReviewRejected 表示已人工拒绝的状态。
	ReviewRejected ReviewState = "rejected"
)

// TrustTier 标识记忆输入来源的可信等级，用于抗间接提示注入。
type TrustTier string

const (
	// TrustOwnerExplicit 表示 Owner 显式编辑、确认卡或长期指示。
	TrustOwnerExplicit TrustTier = "owner_explicit"
	// TrustOwnerSession 表示 Owner 对话流观察。
	TrustOwnerSession TrustTier = "owner_session"
	// TrustTaskEvidence 表示内部员工或自动化执行验证证据。
	TrustTaskEvidence TrustTier = "task_evidence"
	// TrustExternalUntrust 表示外部网页、访客或未验证群源输入。
	TrustExternalUntrust TrustTier = "external_untrust"
)

// Scope 定义 Fusion 记忆的物理七字段作用域（原六元组加细分受众类型）。
type Scope struct {
	Owner        string `json:"owner"`
	Agent        string `json:"agent"`
	Workspace    string `json:"workspace"`
	Project      string `json:"project"`
	AudienceKind string `json:"audienceKind"`
	AudienceID   string `json:"audienceId"`
	Kind         string `json:"kind"`
}

// Normalize 返回标准化后的 Scope 副本（空 Agent 默认归一为 root，空 AudienceKind 默认为 personal）。
func (s Scope) Normalize() Scope {
	out := Scope{
		Owner:        strings.TrimSpace(s.Owner),
		Agent:        strings.TrimSpace(s.Agent),
		Workspace:    strings.TrimSpace(s.Workspace),
		Project:      strings.TrimSpace(s.Project),
		AudienceKind: strings.TrimSpace(s.AudienceKind),
		AudienceID:   strings.TrimSpace(s.AudienceID),
		Kind:         strings.TrimSpace(s.Kind),
	}
	if out.Agent == "" {
		out.Agent = "root"
	}
	if out.AudienceKind == "" {
		out.AudienceKind = "personal"
	}
	return out
}

// Valid 检查 Scope 是否包含必需的 Owner 与 Kind 字段。
func (s Scope) Valid() bool {
	n := s.Normalize()
	return n.Owner != "" && n.Kind != ""
}

// MountPoint 描述 3 层 Base Share 读时继承链上的单个挂载节点。
type MountPoint struct {
	MountAlias string `json:"mountAlias"`
	Scope      Scope  `json:"scope"`
	ScopeLevel int    `json:"scopeLevel"`
	ReadOnly   bool   `json:"readOnly"`
}

// ReadChain 描述经隐私防火墙裁剪后的可写域与只读继承链。
type ReadChain struct {
	Writable Scope        `json:"writable"`
	Mounts   []MountPoint `json:"mounts"`
}

// Actor 标识执行记忆变更或沉淀的主体身份。
type Actor struct {
	ID   string `json:"id"`
	Role string `json:"role"`
}

// Document 表示存储层托管的单篇分层 Markdown 记忆文档。
type Document struct {
	ID                string         `json:"id"`
	Scope             Scope          `json:"scope"`
	Level             Level          `json:"level"`
	VirtualPath       string         `json:"virtualPath"`
	Title             string         `json:"title"`
	Summary           string         `json:"summary"`
	Type              MemoryType     `json:"type"`
	Status            Status         `json:"status"`
	ReviewState       ReviewState    `json:"reviewState,omitempty"`
	TrustTier         TrustTier      `json:"trustTier,omitempty"`
	Enabled           bool           `json:"enabled"`
	Pinned            bool           `json:"pinned"`
	StaleSuspected    bool           `json:"staleSuspected,omitempty"`
	BodyMarkdown      string         `json:"bodyMarkdown"`
	StructuredPayload map[string]any `json:"structuredPayload,omitempty"`
	HeadTokens        string         `json:"-"`
	BodyTokens        string         `json:"-"`
	Metadata          map[string]any `json:"metadata,omitempty"`
	SourceRef         map[string]any `json:"sourceRef,omitempty"`
	TargetDocID       string         `json:"targetDocId,omitempty"`
	SupersededBy      string         `json:"supersededBy,omitempty"`
	CompactedInto     string         `json:"compactedInto,omitempty"`
	CompactedAt       *time.Time     `json:"compactedAt,omitempty"`
	LastRecalledAt    *time.Time     `json:"lastRecalledAt,omitempty"`
	Revision          uint64         `json:"revision"`
	ExpiresAt         *time.Time     `json:"expiresAt,omitempty"`
	CreatedAt         time.Time      `json:"createdAt"`
	UpdatedAt         time.Time      `json:"updatedAt"`
}

// VersionEntry 表示单条版本审计历史记录。
type VersionEntry struct {
	ID          string         `json:"id"`
	DocID       string         `json:"docId"`
	Revision    uint64         `json:"revision"`
	Event       string         `json:"event"`
	OldMarkdown string         `json:"oldMarkdown,omitempty"`
	NewMarkdown string         `json:"newMarkdown,omitempty"`
	Snapshot    map[string]any `json:"snapshot,omitempty"`
	ActorID     string         `json:"actorId,omitempty"`
	ActorRole   string         `json:"actorRole,omitempty"`
	Reason      string         `json:"reason,omitempty"`
	CreatedAt   time.Time      `json:"createdAt"`
}

// DeliveryReceipt 记录一次提炼或写入交付的幂等指纹与原生文档 ID 列表。
type DeliveryReceipt struct {
	DeliveryKey string    `json:"deliveryKey"`
	ScopeDigest string    `json:"scopeDigest"`
	Fingerprint string    `json:"fingerprint"`
	Profile     string    `json:"profile,omitempty"`
	DocIDs      []string  `json:"docIds"`
	Revision    uint64    `json:"revision"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// RecentMessage 表示对话滑窗中的单条近期消息。
type RecentMessage struct {
	Role      string    `json:"role"`
	Content   string    `json:"content"`
	CreatedAt time.Time `json:"createdAt"`
}

// TreeNode 表示虚拟文件树中的精简目录节点。
type TreeNode struct {
	DocID       string      `json:"docId"`
	Level       Level       `json:"level"`
	VirtualPath string      `json:"virtualPath"`
	Title       string      `json:"title"`
	Summary     string      `json:"summary"`
	Type        MemoryType  `json:"type"`
	Status      Status      `json:"status"`
	ReviewState ReviewState `json:"reviewState,omitempty"`
	Enabled     bool        `json:"enabled"`
	Pinned      bool        `json:"pinned"`
	Revision    uint64      `json:"revision"`
	UpdatedAt   time.Time   `json:"updatedAt"`
}

// SnapshotFile 表示供 Task Sandbox 预冻结挂载的只读记忆文件快照。
type SnapshotFile struct {
	VirtualPath string `json:"virtualPath"`
	MountAlias  string `json:"mountAlias,omitempty"`
	Content     string `json:"content"`
	DocID       string `json:"docId,omitempty"`
	Revision    uint64 `json:"revision,omitempty"`
}

// ResultPage 表示受字节预算与游标约束的一页查询结果。
type ResultPage[T any] struct {
	Items      []T    `json:"items"`
	NextCursor string `json:"nextCursor"`
}
