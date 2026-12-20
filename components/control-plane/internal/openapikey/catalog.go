package openapikey

import (
	"context"
	"slices"
	"strings"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// PrincipalResolver 用于复核委托管理员当前是否仍具备工作区管理权限并解析显示名称。
type PrincipalResolver func(ctx context.Context, userID string) (iam.Principal, error)

// ResourceOption 描述工作区内可供密钥授权绑定的具体业务资源条目。
type ResourceOption struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status,omitempty"`
}

// ResourceCatalogProvider 查询当前工作区各类业务资源的名称与在线状态。
type ResourceCatalogProvider interface {
	ListAutomationFlows(ctx context.Context, workspaceID string) ([]ResourceOption, error)
	ListKnowledgeSyncTasks(ctx context.Context, workspaceID string) ([]ResourceOption, error)
	ListWorkspaceKnowledgeBases(ctx context.Context, principal iam.Principal, workspaceID string) ([]ResourceOption, error)
}

// ManagedAgentCatalog 为可选扩展接口，供 Catalog 提供工作区 Managed Agents 资源目录。
type ManagedAgentCatalog interface {
	ListManagedAgents(ctx context.Context, workspaceID string) ([]ResourceOption, error)
}

// ScopeCatalogItem 描述返回给控制台前端的单个 Scope 能力及候选资源集合。
type ScopeCatalogItem struct {
	Scope        Scope            `json:"scope"`
	Domain       Domain           `json:"domain"`
	Label        string           `json:"label"`
	Description  string           `json:"description"`
	Endpoints    []string         `json:"endpoints"`
	ResourceType ResourceType     `json:"resourceType"`
	Options      []ResourceOption `json:"options"`
}

// ScopeCatalog 表示当前工作区可用 Scope 目录及配额情况。
type ScopeCatalog struct {
	WorkspaceID string             `json:"workspaceId"`
	ActiveCount int                `json:"activeCount"`
	MaxActive   int                `json:"maxActive"`
	Scopes      []ScopeCatalogItem `json:"scopes"`
}

// ListFilter 描述列表接口支持的过滤维度。
type ListFilter struct {
	Domain       Domain
	ResourceType ResourceType
	ResourceID   string
	Status       Status
	Query        string
}

// CreateInput 描述管理员创建新 OpenAPI Key 的服务层入参。
type CreateInput struct {
	WorkspaceID   string
	Name          string
	Description   string
	ExpiresInDays *int
	ExpiresAt     *time.Time
	Grants        []Grant
}

// UpdateInput 描述管理员修改 OpenAPI Key 名称、说明与 Grant 的服务层入参。
type UpdateInput struct {
	WorkspaceID      string
	KeyID            string
	ExpectedRevision int64
	Name             string
	Description      string
	Grants           []Grant
}

// RenewInput 描述管理员延长 OpenAPI Key 有效期的服务层入参。
type RenewInput struct {
	WorkspaceID      string
	KeyID            string
	ExpectedRevision int64
	ExpiresInDays    *int
	ExpiresAt        *time.Time
}

// RotateInput 描述管理员轮换 OpenAPI Key 秘密并可选调整有效期的服务层入参。
type RotateInput struct {
	WorkspaceID      string
	KeyID            string
	ExpectedRevision int64
	ExpiresInDays    *int
	ExpiresAt        *time.Time
}

// Service 编排 OpenAPI Key 的管理权限、身份校验、资源解析与外部 Bearer 认证逻辑。
type Service struct {
	Store     Store
	Resolve   PrincipalResolver
	Catalog   ResourceCatalogProvider
	Now       func() time.Time
	TouchSync bool
}

// ScopeCatalog 返回工作区当前可授权的 Scope 列表、有效密钥数以及关联的业务资源候选项。
func (s Service) ScopeCatalog(ctx context.Context, principal iam.Principal, workspaceID string) (ScopeCatalog, error) {
	ws := strings.TrimSpace(workspaceID)
	if ws == "" {
		return ScopeCatalog{}, ErrInvalid
	}
	if !principal.CanManageWorkspace(ws) {
		return ScopeCatalog{}, ErrForbidden
	}
	keys, err := s.Store.ListWorkspace(ctx, ws)
	if err != nil {
		return ScopeCatalog{}, err
	}
	activeCount := 0
	for _, k := range keys {
		if k.RevokedAt == nil {
			activeCount++
		}
	}
	resMap, err := s.loadResourceMaps(ctx, principal, ws)
	if err != nil {
		return ScopeCatalog{}, err
	}
	specs := AllScopeSpecs()
	items := make([]ScopeCatalogItem, 0, len(specs))
	for _, spec := range specs {
		opts := resMap.optionsFor(spec.ResourceType)
		items = append(items, ScopeCatalogItem{
			Scope:        spec.Scope,
			Domain:       spec.Domain,
			Label:        spec.Label,
			Description:  spec.Description,
			Endpoints:    spec.Endpoints,
			ResourceType: spec.ResourceType,
			Options:      opts,
		})
	}
	return ScopeCatalog{
		WorkspaceID: ws,
		ActiveCount: activeCount,
		MaxActive:   MaxActiveKeysPerWorkspace,
		Scopes:      items,
	}, nil
}

func (s Service) hydrateKeys(ctx context.Context, actor iam.Principal, workspaceID string, keys []Key) ([]Key, error) {
	resMap, err := s.loadResourceMaps(ctx, actor, workspaceID)
	if err != nil {
		return nil, err
	}
	now := s.now()
	ownerCache := make(map[string]iam.Principal)
	out := make([]Key, 0, len(keys))
	for _, key := range keys {
		owner, active := s.checkOwnerCached(ctx, ownerCache, actor, workspaceID, key.CreatedBy)
		key.OwnerActive = active
		if owner.DisplayName != "" {
			key.CreatedByName = owner.DisplayName
		} else {
			key.CreatedByName = key.CreatedBy
		}
		key.Status = ComputeStatus(now, key.ExpiresAt, key.RevokedAt, active)
		key.Grants = resMap.attachRefs(key.Grants)
		out = append(out, key)
	}
	return out, nil
}

func (s Service) checkOwnerCached(ctx context.Context, cache map[string]iam.Principal, actor iam.Principal, ws, ownerID string) (iam.Principal, bool) {
	if actor.SubjectID != "" && actor.SubjectID == ownerID {
		return actor, actor.CanManageWorkspace(ws)
	}
	if cached, ok := cache[ownerID]; ok {
		return cached, cached.CanManageWorkspace(ws)
	}
	if s.Resolve == nil {
		return iam.Principal{SubjectID: ownerID}, true
	}
	resolved, err := s.Resolve(ctx, ownerID)
	if err != nil {
		cache[ownerID] = iam.Principal{}
		return iam.Principal{}, false
	}
	cache[ownerID] = resolved
	return resolved, resolved.CanManageWorkspace(ws)
}

func (s Service) isOwnerActive(ctx context.Context, actor iam.Principal, ws, ownerID string) bool {
	if s.Resolve == nil {
		return true
	}
	if actor.SubjectID != "" && actor.SubjectID == ownerID {
		return actor.CanManageWorkspace(ws)
	}
	resolved, err := s.Resolve(ctx, ownerID)
	if err != nil {
		return false
	}
	return resolved.CanManageWorkspace(ws)
}

func (s Service) resolveUserName(ctx context.Context, cache map[string]string, actor iam.Principal, userID string) (map[string]string, string) {
	if name, ok := cache[userID]; ok {
		return cache, name
	}
	name := userID
	if actor.SubjectID != "" && actor.SubjectID == userID && actor.DisplayName != "" {
		name = actor.DisplayName
	} else if s.Resolve != nil {
		if resolved, err := s.Resolve(ctx, userID); err == nil && resolved.DisplayName != "" {
			name = resolved.DisplayName
		}
	}
	cache[userID] = name
	return cache, name
}

type workspaceResourceMaps struct {
	agents map[string]ResourceOption
	flows  map[string]ResourceOption
	tasks  map[string]ResourceOption
	bases  map[string]ResourceOption
}

func (s Service) loadResourceMaps(ctx context.Context, actor iam.Principal, workspaceID string) (workspaceResourceMaps, error) {
	out := workspaceResourceMaps{
		agents: make(map[string]ResourceOption),
		flows:  make(map[string]ResourceOption),
		tasks:  make(map[string]ResourceOption),
		bases:  make(map[string]ResourceOption),
	}
	if s.Catalog == nil {
		return out, nil
	}
	if agentCatalog, ok := s.Catalog.(ManagedAgentCatalog); ok {
		if agents, err := agentCatalog.ListManagedAgents(ctx, workspaceID); err == nil {
			for _, a := range agents {
				out.agents[a.ID] = a
			}
		}
	}
	if flows, err := s.Catalog.ListAutomationFlows(ctx, workspaceID); err == nil {
		for _, f := range flows {
			out.flows[f.ID] = f
		}
	}
	if tasks, err := s.Catalog.ListKnowledgeSyncTasks(ctx, workspaceID); err == nil {
		for _, t := range tasks {
			out.tasks[t.ID] = t
		}
	}
	if bases, err := s.Catalog.ListWorkspaceKnowledgeBases(ctx, actor, workspaceID); err == nil {
		for _, b := range bases {
			out.bases[b.ID] = b
		}
	}
	return out, nil
}

func (m workspaceResourceMaps) optionsFor(rt ResourceType) []ResourceOption {
	var src map[string]ResourceOption
	switch rt {
	case ResourceManagedAgent:
		src = m.agents
	case ResourceAutomationFlow:
		src = m.flows
	case ResourceKnowledgeSyncTask:
		src = m.tasks
	case ResourceKnowledgeBase:
		src = m.bases
	default:
		return []ResourceOption{}
	}
	opts := make([]ResourceOption, 0, len(src))
	for _, opt := range src {
		opts = append(opts, opt)
	}
	slices.SortFunc(opts, func(a, b ResourceOption) int {
		if c := strings.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return opts
}

func (m workspaceResourceMaps) attachRefs(grants []Grant) []Grant {
	out := make([]Grant, len(grants))
	for i, g := range grants {
		copyGrant := Grant{
			Scope:        g.Scope,
			ResourceType: g.ResourceType,
			ResourceIDs:  slices.Clone(g.ResourceIDs),
		}
		if g.ResourceType != ResourceWorkspace && len(g.ResourceIDs) > 0 {
			refs := make([]ResourceRef, 0, len(g.ResourceIDs))
			for _, id := range g.ResourceIDs {
				refs = append(refs, m.lookupRef(g.ResourceType, id))
			}
			copyGrant.Resources = refs
		}
		out[i] = copyGrant
	}
	return out
}

func (m workspaceResourceMaps) lookupRef(rt ResourceType, id string) ResourceRef {
	var opt ResourceOption
	var found bool
	switch rt {
	case ResourceManagedAgent:
		opt, found = m.agents[id]
	case ResourceAutomationFlow:
		opt, found = m.flows[id]
	case ResourceKnowledgeSyncTask:
		opt, found = m.tasks[id]
	case ResourceKnowledgeBase:
		opt, found = m.bases[id]
	}
	if !found {
		return ResourceRef{ID: id, Name: id, ResourceMissing: true}
	}
	return ResourceRef{ID: id, Name: opt.Name}
}

func filterKeys(keys []Key, filter ListFilter, resourceScoped bool) []Key {
	q := strings.ToLower(strings.TrimSpace(filter.Query))
	out := make([]Key, 0, len(keys))
	for _, k := range keys {
		if matchesKeyFilter(k, q, filter, resourceScoped) {
			out = append(out, k)
		}
	}
	return out
}

func matchesKeyFilter(k Key, q string, filter ListFilter, resourceScoped bool) bool {
	if resourceScoped && (k.RevokedAt != nil || !keyMatchesResource(k, filter.ResourceType, filter.ResourceID)) {
		return false
	}
	if filter.Status != "" && k.Status != filter.Status {
		return false
	}
	if filter.Domain != "" && !keyHasDomain(k, filter.Domain) {
		return false
	}
	return keyMatchesQuery(k, q)
}

func keyMatchesQuery(k Key, q string) bool {
	if q == "" {
		return true
	}
	return strings.Contains(strings.ToLower(k.Name), q) || strings.Contains(strings.ToLower(k.DisplayPrefix), q)
}

func keyHasDomain(k Key, domain Domain) bool {
	prefix := string(domain) + ":"
	for _, g := range k.Grants {
		if strings.HasPrefix(string(g.Scope), prefix) {
			return true
		}
	}
	return false
}

func keyMatchesResource(k Key, rt ResourceType, rid string) bool {
	for _, g := range k.Grants {
		spec, ok := LookupScopeSpec(g.Scope)
		if !ok || spec.ResourceType != rt {
			continue
		}
		if g.ResourceType == ResourceWorkspace {
			return true
		}
		if g.ResourceType == rt && slices.Contains(g.ResourceIDs, rid) {
			return true
		}
	}
	return false
}
