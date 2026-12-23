// Package openapikey 提供平台统一的 Workspace 级 OpenAPI Key 领域模型、多格式凭据校验、Scope 资源匹配与 PostgreSQL 存储。
package openapikey

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
)

// MaxActiveKeysPerWorkspace 定义单个工作区允许持有的未吊销密钥上限。
const MaxActiveKeysPerWorkspace = 50

// ExpiringSoonWindow 定义“即将过期”状态的提前预警时间窗口。
const ExpiringSoonWindow = 14 * 24 * time.Hour

// LastUsedTouchThrottle 定义外部 API 高频调用时刷新 last_used_at 的最短时间间隔。
const LastUsedTouchThrottle = time.Minute

// Domain 表示 OpenAPI 能力域分类。
type Domain string

const (
	// DomainAutopilot 表示 Autopilot Managed Agents 会话与调用能力域。
	DomainAutopilot Domain = "autopilot"
	// DomainAutomation 表示自动流程与运行能力域。
	DomainAutomation Domain = "automation"
	// DomainKnowledge 表示知识同步与知识检索能力域。
	DomainKnowledge Domain = "knowledge"
)

// Scope 表示开放给 OpenAPI Key 的单一原子权限标识。
type Scope string

const (
	// ScopeAutopilotSessionsInvoke 允许创建 Managed Agent 会话并向会话发送用户输入或审批事件。
	ScopeAutopilotSessionsInvoke Scope = "autopilot:sessions:invoke"
	// ScopeAutopilotSessionsRead 允许读取 Managed Agent 会话列表、状态详情与流式事件。
	ScopeAutopilotSessionsRead Scope = "autopilot:sessions:read"
	// ScopeAutomationRunsCreate 允许通过 OpenAPI 触发流程运行并读取触发回执。
	ScopeAutomationRunsCreate Scope = "automation:runs:create"
	// ScopeAutomationRunsRead 允许通过 OpenAPI 查询已授权流程的运行记录与节点输出。
	ScopeAutomationRunsRead Scope = "automation:runs:read"
	// ScopeKnowledgeSyncImport 允许向已授权的 API 类型知识同步任务推送文档。
	ScopeKnowledgeSyncImport Scope = "knowledge:sync:import"
	// ScopeKnowledgeBasesSearch 允许列举与检索工作区已授权的知识库。
	ScopeKnowledgeBasesSearch Scope = "knowledge:bases:search"
	// ScopeKnowledgeDocumentsRead 允许读取已授权知识库内的已发布文档与正文。
	ScopeKnowledgeDocumentsRead Scope = "knowledge:documents:read"
)

// ResourceType 表示 Grant 绑定的目标资源范围类别。
type ResourceType string

const (
	// ResourceWorkspace 表示通配工作区内当前 Scope 对应的全部允许资源。
	ResourceWorkspace ResourceType = "workspace"
	// ResourceManagedAgent 表示指定一个或多个 Managed Agent。
	ResourceManagedAgent ResourceType = "managed_agent"
	// ResourceAutomationFlow 表示指定一个或多个 Automation Flow。
	ResourceAutomationFlow ResourceType = "automation_flow"
	// ResourceKnowledgeSyncTask 表示指定一个或多个 API 类型知识同步任务。
	ResourceKnowledgeSyncTask ResourceType = "knowledge_sync_task"
	// ResourceKnowledgeBase 表示指定一个或多个工作区知识库。
	ResourceKnowledgeBase ResourceType = "knowledge_base"
)

// HashScheme 表示持久化密钥摘要所使用的前缀与验证协议版本。
type HashScheme string

const (
	// HashSchemeFokV1 表示统一 OpenAPI Key 标准格式 fok_<id>_<secret>。
	HashSchemeFokV1 HashScheme = "fok_v1"
	// HashSchemeLegacyFsk 表示从 agent_flow_tokens 迁移的存量 fsk_<id>_<secret>。
	HashSchemeLegacyFsk HashScheme = "legacy_fsk"
	// HashSchemeLegacyKsk 表示从 document_sync_import_tokens 迁移的存量 ksk_<secret>。
	HashSchemeLegacyKsk HashScheme = "legacy_ksk"
)

// Status 表示密钥的计算展示状态。
type Status string

const (
	// StatusActive 表示密钥有效且未接近过期门槛。
	StatusActive Status = "active"
	// StatusExpiringSoon 表示密钥仍有效但将在 14 天内过期。
	StatusExpiringSoon Status = "expiring_soon"
	// StatusExpired 表示密钥已超过 expiresAt（可通过续期恢复）。
	StatusExpired Status = "expired"
	// StatusOwnerInactive 表示委托管理员已失去工作区管理权限（可通过管理员接管恢复）。
	StatusOwnerInactive Status = "owner_inactive"
	// StatusRevoked 表示密钥已人工吊销（不可恢复与不可续期）。
	StatusRevoked Status = "revoked"
)

// Action 表示密钥生命周期审计事件动作。
type Action string

const (
	ActionCreated      Action = "created"
	ActionUpdated      Action = "updated"
	ActionRenewed      Action = "renewed"
	ActionRotated      Action = "rotated"
	ActionOwnerRebound Action = "owner_rebound"
	ActionRevoked      Action = "revoked"
)

var (
	// ErrNotFound 表示目标密钥或工作区记录不存在。
	ErrNotFound = errors.New("openapi key not found")
	// ErrForbidden 表示调用方缺少操作当前工作区密钥的权限。
	ErrForbidden = errors.New("openapi key access forbidden")
	// ErrInvalid 表示请求参数不符合字段约束或 Scope 与资源类型不匹配。
	ErrInvalid = errors.New("openapi key invalid input")
	// ErrInvalidExpiry 表示有效期参数非正数、超过 366 天或互斥字段填写有误。
	ErrInvalidExpiry = errors.New("openapi key invalid expiry")
	// ErrConflict 表示 expectedRevision 并发乐观锁冲突。
	ErrConflict = errors.New("openapi key revision conflict")
	// ErrLimitReached 表示当前工作区未吊销密钥数量已达到 50 把上限。
	ErrLimitReached = errors.New("openapi key limit reached")
	// ErrRevokedImmutable 表示已吊销密钥不允许编辑、续期、轮换或接管。
	ErrRevokedImmutable = errors.New("revoked openapi key is immutable")
	// ErrInvalidToken 表示外部请求的 Bearer 凭据缺失、格式非法、已过期或已吊销。
	ErrInvalidToken = errors.New("openapi key token invalid")
	// ErrOwnerInactive 表示密钥委托人当前不再具备工作区管理权限。
	ErrOwnerInactive = errors.New("openapi key owner inactive")
	// ErrInsufficientScope 表示密钥未授权当前接口所需的 Scope。
	ErrInsufficientScope = errors.New("openapi key insufficient scope")
	// ErrResourceForbidden 表示密钥虽拥有对应 Scope，但无权访问目标资源 ID。
	ErrResourceForbidden = errors.New("openapi key resource forbidden")
)

// LegacyConstraints 保存从旧表迁移密钥的附加防篡改约束。
type LegacyConstraints struct {
	TargetHash string `json:"targetHash,omitempty"`
}

// ResourceRef 描述单条 Grant 中绑定的目标资源解析视图。
type ResourceRef struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	ResourceMissing bool   `json:"resourceMissing"`
}

// Grant 描述密钥在单一 Scope 下允许访问的资源范围。
type Grant struct {
	Scope        Scope         `json:"scope"`
	ResourceType ResourceType  `json:"resourceType"`
	ResourceIDs  []string      `json:"resourceIds,omitempty"`
	Resources    []ResourceRef `json:"resources,omitempty"`
}

// Key 描述工作区 OpenAPI Key 的持久化与响应元数据（不含秘密明文和哈希）。
type Key struct {
	ID                string             `json:"id"`
	WorkspaceID       string             `json:"workspaceId"`
	Name              string             `json:"name"`
	Description       string             `json:"description,omitempty"`
	DisplayPrefix     string             `json:"displayPrefix"`
	HashScheme        HashScheme         `json:"hashScheme"`
	Revision          int64              `json:"revision"`
	CreatedBy         string             `json:"createdBy"`
	CreatedByName     string             `json:"createdByName,omitempty"`
	OwnerActive       bool               `json:"ownerActive"`
	Status            Status             `json:"status"`
	CreatedAt         time.Time          `json:"createdAt"`
	ExpiresAt         time.Time          `json:"expiresAt"`
	LastUsedAt        *time.Time         `json:"lastUsedAt,omitempty"`
	RevokedAt         *time.Time         `json:"revokedAt,omitempty"`
	RevokedBy         string             `json:"revokedBy,omitempty"`
	LegacySource      string             `json:"legacySource,omitempty"`
	LegacyConstraints *LegacyConstraints `json:"legacyConstraints,omitempty"`
	Grants            []Grant            `json:"grants"`
}

// CreatedKey 表示创建或轮换密钥后仅返回一次的完整响应结果。
type CreatedKey struct {
	Key   Key    `json:"key"`
	Token string `json:"token"`
}

// Event 描述单条 OpenAPI Key 生命周期审计日志。
type Event struct {
	ID          int64     `json:"id"`
	KeyID       string    `json:"keyId"`
	WorkspaceID string    `json:"workspaceId"`
	Revision    int64     `json:"revision"`
	Action      Action    `json:"action"`
	ActorID     string    `json:"actorId"`
	ActorName   string    `json:"actorName,omitempty"`
	Summary     string    `json:"summary"`
	CreatedAt   time.Time `json:"createdAt"`
}

// Caller 表示外部 OpenAPI 请求经统一鉴权中间件验证后的机器调用上下文。
type Caller struct {
	KeyID             string
	WorkspaceID       string
	OwnerSubjectID    string
	HashScheme        HashScheme
	LegacyConstraints *LegacyConstraints
	Grants            []Grant
}

type callerContextKey struct{}

// WithCaller 将已通过认证的机器 OpenAPI 调用方上下文写入 context。
func WithCaller(ctx context.Context, caller Caller) context.Context {
	return context.WithValue(ctx, callerContextKey{}, caller)
}

// CallerFromContext 从 context 提取已验证的 OpenAPI 调用方信息；未命中返回 zero value 与 false。
func CallerFromContext(ctx context.Context) (Caller, bool) {
	caller, ok := ctx.Value(callerContextKey{}).(Caller)
	return caller, ok && caller.KeyID != ""
}

// HasScope 判断当前机器调用方是否已被授予指定 Scope。
func (c Caller) HasScope(scope Scope) bool {
	return c.grantFor(scope) != nil
}

// Allows 判断当前机器调用方在指定 Scope 下是否有权访问具体资源 ID。
func (c Caller) Allows(scope Scope, resourceType ResourceType, resourceID string) bool {
	grant := c.grantFor(scope)
	if grant == nil || strings.TrimSpace(resourceID) == "" {
		return false
	}
	if grant.ResourceType == ResourceWorkspace {
		return true
	}
	return grant.ResourceType == resourceType && slices.Contains(grant.ResourceIDs, resourceID)
}

// AllowedIDs 返回指定 Scope 下的限定资源 ID 列表；若为工作区通配授权则第二个返回值为 true。
func (c Caller) AllowedIDs(scope Scope, resourceType ResourceType) ([]string, bool) {
	grant := c.grantFor(scope)
	if grant == nil {
		return nil, false
	}
	if grant.ResourceType == ResourceWorkspace {
		return nil, true
	}
	if grant.ResourceType != resourceType {
		return nil, false
	}
	return slices.Clone(grant.ResourceIDs), false
}

func (c Caller) grantFor(scope Scope) *Grant {
	for idx := range c.Grants {
		if c.Grants[idx].Scope == scope {
			return &c.Grants[idx]
		}
	}
	return nil
}

// ScopeSpec 描述单个 Scope 对应的能力域、开放端点和绑定资源模型。
type ScopeSpec struct {
	Scope        Scope
	Domain       Domain
	Label        string
	Description  string
	Endpoints    []string
	ResourceType ResourceType
}

// AllScopeSpecs 返回平台支持的全部 OpenAPI Scope 定义目录。
func AllScopeSpecs() []ScopeSpec {
	return []ScopeSpec{
		{
			Scope:        ScopeAutopilotSessionsInvoke,
			Domain:       DomainAutopilot,
			Label:        "Managed Agent 会话创建与对话",
			Description:  "允许通过 OpenAI Agents API、Claude Managed Agents 或原生 Autopilot API 创建会话并发送交互事件。",
			Endpoints:    []string{"POST /api/autopilot/compat/openai/v1/agents/sessions", "POST /api/autopilot/compat/anthropic/v1/sessions", "POST /api/v1/autopilot/agents/{id}/sessions"},
			ResourceType: ResourceManagedAgent,
		},
		{
			Scope:        ScopeAutopilotSessionsRead,
			Domain:       DomainAutopilot,
			Label:        "Managed Agent 会话状态与事件流读取",
			Description:  "允许读取已授权 Managed Agent 的会话列表、详情与实时 SSE 事件流。",
			Endpoints:    []string{"GET /api/autopilot/compat/openai/v1/agents/sessions/{id}", "GET /api/autopilot/compat/anthropic/v1/sessions/{id}/events/stream", "GET /api/v1/autopilot/sessions"},
			ResourceType: ResourceManagedAgent,
		},
		{
			Scope:        ScopeAutomationRunsCreate,
			Domain:       DomainAutomation,
			Label:        "运行创建与回执",
			Description:  "允许外部系统异步触发已发布 Automation Flow 运行并查询触发回执状态。",
			Endpoints:    []string{"POST /api/v1/agent-flows/run-create", "GET /api/v1/agent-flows/run-receipt"},
			ResourceType: ResourceAutomationFlow,
		},
		{
			Scope:        ScopeAutomationRunsRead,
			Domain:       DomainAutomation,
			Label:        "运行状态与节点输出读取",
			Description:  "允许查询已授权 Automation Flow 的历史运行记录、实时状态与节点结构化输出。",
			Endpoints:    []string{"GET /api/v1/cowork/run-get", "GET /api/v1/cowork/run-list"},
			ResourceType: ResourceAutomationFlow,
		},
		{
			Scope:        ScopeKnowledgeSyncImport,
			Domain:       DomainKnowledge,
			Label:        "业务 API 同步推送导入",
			Description:  "允许外部业务系统向指定 API 类型知识同步任务推送 Markdown 或纯文本知识文档。",
			Endpoints:    []string{"POST /api/v1/knowledge-sync/import"},
			ResourceType: ResourceKnowledgeSyncTask,
		},
		{
			Scope:        ScopeKnowledgeBasesSearch,
			Domain:       DomainKnowledge,
			Label:        "知识库语义检索",
			Description:  "允许列举当前工作区被授权的知识库并执行语义与关键词混合检索。",
			Endpoints:    []string{"POST /api/v1/knowledge-base/search", "GET /api/v1/knowledge-base/list-workspace"},
			ResourceType: ResourceKnowledgeBase,
		},
		{
			Scope:        ScopeKnowledgeDocumentsRead,
			Domain:       DomainKnowledge,
			Label:        "已发布知识文档读取",
			Description:  "允许分页查询与下载已发布文档及其正文内容（不返回未发布草稿）。",
			Endpoints:    []string{"GET /api/v1/knowledge-document/list", "GET /api/v1/knowledge-document/get", "GET /api/v1/knowledge-document/content"},
			ResourceType: ResourceKnowledgeBase,
		},
	}
}

// LookupScopeSpec 根据 Scope 标识查找平台能力定义，未找到返回 false。
func LookupScopeSpec(scope Scope) (ScopeSpec, bool) {
	for _, spec := range AllScopeSpecs() {
		if spec.Scope == scope {
			return spec, true
		}
	}
	return ScopeSpec{}, false
}

// ComputeStatus 根据吊销、委托人活跃性及过期时间计算密钥状态（优先级：已吊销 > 已过期 > 委托人失效 > 即将过期 > 有效）。
func ComputeStatus(now time.Time, expiresAt time.Time, revokedAt *time.Time, ownerActive bool) Status {
	if revokedAt != nil {
		return StatusRevoked
	}
	if !now.Before(expiresAt) {
		return StatusExpired
	}
	if !ownerActive {
		return StatusOwnerInactive
	}
	if expiresAt.Sub(now) <= ExpiringSoonWindow {
		return StatusExpiringSoon
	}
	return StatusActive
}

// ResolveExpiry 校验互斥的 expiresInDays 与 expiresAt 参数并计算目标过期 UTC 时间。
func ResolveExpiry(now time.Time, expiresInDays *int, expiresAt *time.Time) (time.Time, error) {
	if (expiresInDays == nil && expiresAt == nil) || (expiresInDays != nil && expiresAt != nil) {
		return time.Time{}, ErrInvalidExpiry
	}
	if expiresInDays != nil {
		if *expiresInDays < 1 || *expiresInDays > 365 {
			return time.Time{}, ErrInvalidExpiry
		}
		return now.UTC().AddDate(0, 0, *expiresInDays), nil
	}
	target := expiresAt.UTC()
	maxAllowed := now.UTC().Add(366 * 24 * time.Hour)
	if !target.After(now.UTC()) || target.After(maxAllowed) {
		return time.Time{}, ErrInvalidExpiry
	}
	return target, nil
}

// NormalizeGrants 校验并规范化密钥授权清单：拒绝空集、重复 Scope、未知 Scope 或未选资源的非通配项。
func NormalizeGrants(input []Grant) ([]Grant, error) {
	if len(input) == 0 {
		return nil, ErrInvalid
	}
	seen := make(map[Scope]struct{}, len(input))
	out := make([]Grant, 0, len(input))
	for _, item := range input {
		spec, ok := LookupScopeSpec(item.Scope)
		if !ok {
			return nil, ErrInvalid
		}
		if _, dup := seen[item.Scope]; dup {
			return nil, ErrInvalid
		}
		seen[item.Scope] = struct{}{}
		normalized, err := normalizeSingleGrant(item, spec.ResourceType)
		if err != nil {
			return nil, err
		}
		out = append(out, normalized)
	}
	return out, nil
}

func normalizeSingleGrant(item Grant, expectedResource ResourceType) (Grant, error) {
	if item.ResourceType == ResourceWorkspace {
		if len(item.ResourceIDs) > 0 {
			return Grant{}, ErrInvalid
		}
		return Grant{Scope: item.Scope, ResourceType: ResourceWorkspace, ResourceIDs: []string{}}, nil
	}
	if item.ResourceType != expectedResource {
		return Grant{}, ErrInvalid
	}
	ids := cleanUniqueStrings(item.ResourceIDs)
	if len(ids) == 0 {
		return Grant{}, ErrInvalid
	}
	return Grant{Scope: item.Scope, ResourceType: expectedResource, ResourceIDs: ids}, nil
}

func cleanUniqueStrings(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, raw := range values {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if _, exists := seen[trimmed]; exists {
			continue
		}
		seen[trimmed] = struct{}{}
		out = append(out, trimmed)
	}
	return out
}
