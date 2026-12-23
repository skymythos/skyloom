package assetlibrary

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library/mcpassetpolicy"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// BuiltinMCPPolicy 是官方远端 MCP 的企业开放策略，独立于不可变发布；无记录等同关闭。
// 平台业务 MCP 沿用资源授权，不读取或保存额外开放策略。
// AllowedTools=nil 沿用发布范围，[] 禁用全部工具；策略不能扩大发布白名单。
type BuiltinMCPPolicy struct {
	AssetID      string    `json:"assetId"`
	Builtin      bool      `json:"builtin"`
	Enabled      bool      `json:"enabled"`
	AllowedTools []string  `json:"allowedTools"`
	DeniedTools  []string  `json:"deniedTools,omitempty"`
	Revision     uint64    `json:"revision"`
	UpdatedBy    string    `json:"updatedBy,omitempty"`
	UpdatedAt    time.Time `json:"updatedAt,omitzero"`
	execution    *MCPAssetPolicy
}

// BuiltinMCPPolicyView 提供管理员目录，包括普通读取接口不可见的关闭项。
// Tools 是各保留发布版本声明的工具名并集，空数组表示未声明有限工具目录。
type BuiltinMCPPolicyView struct {
	BuiltinMCPPolicy
	Name        string   `json:"name"`
	DisplayName string   `json:"displayName"`
	Description string   `json:"description"`
	Tools       []string `json:"tools"`
}

// SaveBuiltinMCPPolicyRequest 显式携带并发版本；首次保存 expectedRevision=0。
type SaveBuiltinMCPPolicyRequest struct {
	AssetID          string   `json:"assetId"`
	Enabled          bool     `json:"enabled"`
	AllowedTools     []string `json:"allowedTools"`
	ExpectedRevision uint64   `json:"expectedRevision"`
}

// BuiltinMCPPolicyStore 原子保存策略及审计；缺失返回 ErrNotFound，版本不符返回 ErrRevisionConflict。
type BuiltinMCPPolicyStore interface {
	GetBuiltinMCPPolicy(context.Context, string) (BuiltinMCPPolicy, error)
	SaveBuiltinMCPPolicy(context.Context, BuiltinMCPPolicy, uint64) (BuiltinMCPPolicy, error)
}

// UseBuiltinMCPPolicyStore 在接收请求前安装企业策略存储；nil 被拒绝。
func (s *Service) UseBuiltinMCPPolicyStore(store BuiltinMCPPolicyStore) error {
	if store == nil {
		return ErrInvalid
	}
	s.builtinPolicyStore = store
	return nil
}

// ListBuiltinMCPPolicies 仅允许企业管理员查看官方远端服务的策略目录；成员返回 ErrForbidden。
func (s *Service) ListBuiltinMCPPolicies(ctx context.Context, p identity.Principal) ([]BuiltinMCPPolicyView, error) {
	if !builtinPolicyAdmin(p) {
		return nil, ErrForbidden
	}
	assets, err := s.repository.List(ctx, ListFilter{Scope: ScopePublic, Kind: KindMCP})
	if err != nil {
		return nil, err
	}
	views := []BuiltinMCPPolicyView{}
	for _, asset := range assets {
		if !asset.Builtin {
			continue
		}
		policy, err := s.BuiltinMCPToolPolicy(ctx, asset.ID)
		if err != nil {
			return nil, err
		}
		view, err := builtinPolicyView(asset, policy)
		if err != nil {
			return nil, err
		}
		views = append(views, view)
	}
	slices.SortFunc(views, func(a, b BuiltinMCPPolicyView) int {
		if a.Name < b.Name {
			return -1
		}
		if a.Name > b.Name {
			return 1
		}
		return 0
	})
	return views, nil
}

// SaveBuiltinMCPPolicy 原子提交企业策略和审计，不更改发布摘要或已有连接配置。
// 首次开启 → revision=1；过期 expectedRevision 或未知工具 → 拒绝且保留原策略。
func (s *Service) SaveBuiltinMCPPolicy(ctx context.Context, p identity.Principal, q SaveBuiltinMCPPolicyRequest) (BuiltinMCPPolicyView, error) {
	if !builtinPolicyAdmin(p) {
		return BuiltinMCPPolicyView{}, ErrForbidden
	}
	asset, err := s.builtinPolicyAsset(ctx, q.AssetID)
	if err != nil {
		return BuiltinMCPPolicyView{}, err
	}
	view, err := builtinPolicyView(asset, BuiltinMCPPolicy{})
	if err != nil {
		return BuiltinMCPPolicyView{}, err
	}
	if err := validateBuiltinPolicyTools(q.AllowedTools, view.Tools); err != nil {
		return BuiltinMCPPolicyView{}, err
	}
	policy := BuiltinMCPPolicy{AssetID: asset.ID, Builtin: true, Enabled: q.Enabled, AllowedTools: slices.Clone(q.AllowedTools), Revision: q.ExpectedRevision + 1, UpdatedBy: p.SubjectID, UpdatedAt: s.now().UTC()}
	saved, err := s.builtinPolicyStore.SaveBuiltinMCPPolicy(ctx, policy, q.ExpectedRevision)
	if err != nil {
		return BuiltinMCPPolicyView{}, err
	}
	return builtinPolicyView(asset, saved)
}

func builtinPolicyAdmin(p identity.Principal) bool {
	return p.SubjectID != "" && !p.IsService() && p.CanGovernTeam()
}

// BuiltinMCPToolPolicy 为全量 MCP 返回网关层实时开放策略：
// 1. 平台非 MCP 资产返回 Enabled=true；
// 2. 官方内置远端 MCP 读取 BuiltinMCPPolicyStore，并叠加 MCPAssetPolicyStore 的收窄（只收紧不放宽）；
// 3. 普通 Marketplace MCP 读取 MCPAssetPolicyStore，无记录时默认开放，有记录时透传禁用状态、DefaultPolicy=deny 白名单与单工具 deny 列表。
// 此方法不认证 HTTP 调用方，调用者必须先完成内部服务鉴权。
func (s *Service) BuiltinMCPToolPolicy(ctx context.Context, assetID string) (BuiltinMCPPolicy, error) {
	asset, err := s.loadAsset(ctx, assetID)
	if err != nil {
		return BuiltinMCPPolicy{}, err
	}
	if asset.Kind != KindMCP {
		return BuiltinMCPPolicy{AssetID: assetID, Enabled: true}, nil
	}
	if !asset.Builtin {
		return s.ordinaryMCPGatewayPolicy(ctx, assetID)
	}
	policy, err := s.builtinPolicyStore.GetBuiltinMCPPolicy(ctx, assetID)
	policy.Builtin = true
	if errors.Is(err, ErrNotFound) {
		return BuiltinMCPPolicy{AssetID: assetID, Builtin: true}, nil
	}
	if err != nil {
		return BuiltinMCPPolicy{}, err
	}
	return s.applyAssetPolicyRestriction(ctx, assetID, policy)
}

func (s *Service) ordinaryMCPGatewayPolicy(ctx context.Context, assetID string) (BuiltinMCPPolicy, error) {
	if s.mcpAssetPolicyStore == nil {
		return BuiltinMCPPolicy{AssetID: assetID, Enabled: true}, nil
	}
	ap, err := s.mcpAssetPolicyStore.GetMCPAssetPolicy(ctx, assetID)
	if errors.Is(err, mcpassetpolicy.ErrNotFound) || errors.Is(err, ErrNotFound) {
		return BuiltinMCPPolicy{AssetID: assetID, Enabled: true}, nil
	}
	if err != nil {
		return BuiltinMCPPolicy{}, mapMCPAssetPolicyErr(err)
	}
	out := BuiltinMCPPolicy{
		AssetID:   assetID,
		Builtin:   false,
		Enabled:   ap.Enabled,
		Revision:  ap.Revision,
		UpdatedBy: ap.UpdatedBy,
		UpdatedAt: ap.UpdatedAt,
	}
	if !ap.Enabled {
		return out, nil
	}
	return mergeMCPAssetGatewayLists(out, ap), nil
}

func (s *Service) applyAssetPolicyRestriction(ctx context.Context, assetID string, policy BuiltinMCPPolicy) (BuiltinMCPPolicy, error) {
	if s.mcpAssetPolicyStore == nil || !policy.Enabled {
		return policy, nil
	}
	ap, err := s.mcpAssetPolicyStore.GetMCPAssetPolicy(ctx, assetID)
	if errors.Is(err, mcpassetpolicy.ErrNotFound) || errors.Is(err, ErrNotFound) {
		return policy, nil
	}
	if err != nil {
		return BuiltinMCPPolicy{}, mapMCPAssetPolicyErr(err)
	}
	return mergeMCPAssetGatewayLists(policy, ap), nil
}

func (p BuiltinMCPPolicy) ManagedToolPolicy(name string) MCPToolExecutionPolicy {
	if !p.Enabled || name == "" || slices.Contains(p.DeniedTools, name) || p.AllowedTools != nil && !slices.Contains(p.AllowedTools, name) {
		return MCPToolPolicyDeny
	}
	if p.execution == nil {
		return MCPToolPolicyAllow
	}
	rule, ok := p.execution.ToolPolicies[name]
	if !ok {
		rule = p.execution.DefaultPolicy
	}
	return MCPToolExecutionPolicy(mcpassetpolicy.Restrict(string(rule), ""))
}

func mergeMCPAssetGatewayLists(base BuiltinMCPPolicy, ap MCPAssetPolicy) BuiltinMCPPolicy {
	base.execution = &ap
	if ap.DefaultPolicy == MCPToolPolicyDeny {
		allowed := make([]string, 0)
		for name, decision := range ap.ToolPolicies {
			if decision != MCPToolPolicyAllow && decision != MCPToolPolicyAsk {
				continue
			}
			if base.AllowedTools == nil || slices.Contains(base.AllowedTools, name) {
				allowed = append(allowed, name)
			}
		}
		slices.Sort(allowed)
		base.AllowedTools = allowed
		return base
	}
	var denied []string
	for name, decision := range ap.ToolPolicies {
		if decision == MCPToolPolicyDeny {
			denied = append(denied, name)
		}
	}
	slices.Sort(denied)
	base.DeniedTools = denied
	return base
}

type MCPToolExecutionPolicy = mcpassetpolicy.ToolExecutionPolicy

const (
	MCPToolPolicyInherit = mcpassetpolicy.PolicyInherit
	MCPToolPolicyAllow   = mcpassetpolicy.PolicyAllow
	MCPToolPolicyAsk     = mcpassetpolicy.PolicyAsk
	MCPToolPolicyDeny    = mcpassetpolicy.PolicyDeny
)

type MCPAssetPolicy = mcpassetpolicy.Policy
type SaveMCPAssetPolicyRequest = mcpassetpolicy.SaveRequest
type MCPAssetPolicyStore = mcpassetpolicy.Store

func NewMemoryMCPAssetPolicyStore() *mcpassetpolicy.MemoryStore {
	return mcpassetpolicy.NewMemoryStore()
}

func NewPostgresMCPAssetPolicyStore(pool *pgxpool.Pool) *mcpassetpolicy.PostgresStore {
	return mcpassetpolicy.NewPostgresStore(pool)
}

func ProjectMCPToolHints(pol MCPAssetPolicy) (string, map[string]string) {
	return mcpassetpolicy.ProjectToolHints(pol)
}

func (s *Service) UseMCPAssetPolicyStore(store MCPAssetPolicyStore) error {
	if store == nil {
		return ErrInvalid
	}
	s.mcpAssetPolicyStore = store
	return nil
}

func (s *Service) GetMCPAssetPolicy(ctx context.Context, p identity.Principal, assetID string) (MCPAssetPolicy, error) {
	asset, err := s.mcpPolicyTargetAsset(ctx, assetID)
	if err != nil {
		return MCPAssetPolicy{}, err
	}
	if !canRead(p, asset) {
		return MCPAssetPolicy{}, ErrForbidden
	}
	if !visibleToReader(p, asset) && !p.IsPlatformAdmin() {
		return MCPAssetPolicy{}, ErrNotFound
	}
	builtinEnabled, err := s.resolveBuiltinAccessForRead(ctx, p, asset)
	if err != nil {
		return MCPAssetPolicy{}, err
	}
	policy, err := mcpassetpolicy.ResolveEffective(ctx, s.mcpAssetPolicyStore, asset.ID, asset.Builtin, builtinEnabled)
	return policy, mapMCPAssetPolicyErr(err)
}

func (s *Service) SaveMCPAssetPolicy(ctx context.Context, p identity.Principal, q SaveMCPAssetPolicyRequest) (MCPAssetPolicy, error) {
	asset, err := s.mcpPolicyTargetAsset(ctx, q.AssetID)
	if err != nil {
		return MCPAssetPolicy{}, err
	}
	if !canSaveMCPAssetPolicy(p, asset) {
		return MCPAssetPolicy{}, ErrForbidden
	}
	if err := mcpassetpolicy.ValidateSaveRequest(q); err != nil {
		return MCPAssetPolicy{}, ErrInvalid
	}
	enabled := q.Enabled
	if asset.Builtin {
		if enabled, err = s.lookupBuiltinEnabled(ctx, asset.ID); err != nil {
			return MCPAssetPolicy{}, err
		}
	}
	saved, err := s.mcpAssetPolicyStore.SaveMCPAssetPolicy(ctx, mcpassetpolicy.BuildPolicyForSave(asset.ID, asset.Builtin, enabled, p.SubjectID, s.now(), q), q.ExpectedRevision)
	if err != nil {
		return MCPAssetPolicy{}, mapMCPAssetPolicyErr(err)
	}
	saved.Builtin, saved.Enabled = asset.Builtin, enabled
	if saved.ToolPolicies == nil {
		saved.ToolPolicies = map[string]MCPToolExecutionPolicy{}
	}
	return saved, nil
}

func (s *Service) EffectiveMCPAssetPolicy(ctx context.Context, assetID string) (MCPAssetPolicy, error) {
	asset, err := s.mcpPolicyTargetAsset(ctx, assetID)
	if err != nil {
		return MCPAssetPolicy{}, err
	}
	builtinEnabled := true
	if asset.Builtin {
		if builtinEnabled, err = s.lookupBuiltinEnabled(ctx, asset.ID); err != nil {
			return MCPAssetPolicy{}, err
		}
	}
	policy, err := mcpassetpolicy.ResolveEffective(ctx, s.mcpAssetPolicyStore, asset.ID, asset.Builtin, builtinEnabled)
	return policy, mapMCPAssetPolicyErr(err)
}

func (s *Service) resolveBuiltinAccessForRead(ctx context.Context, p identity.Principal, asset Asset) (bool, error) {
	if !asset.Builtin {
		return true, nil
	}
	enabled, err := s.lookupBuiltinEnabled(ctx, asset.ID)
	if err != nil {
		return false, err
	}
	if !enabled && !builtinPolicyAdmin(p) {
		return false, ErrForbidden
	}
	return enabled, nil
}

func (s *Service) lookupBuiltinEnabled(ctx context.Context, assetID string) (bool, error) {
	bp, err := s.builtinPolicyStore.GetBuiltinMCPPolicy(ctx, assetID)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return bp.Enabled, nil
}

func (s *Service) mcpPolicyTargetAsset(ctx context.Context, assetID string) (Asset, error) {
	asset, err := s.loadAsset(ctx, assetID)
	if err != nil {
		return Asset{}, err
	}
	if asset.Kind != KindMCP || asset.Status == StatusDeleted {
		return Asset{}, ErrNotFound
	}
	return asset, nil
}

func canSaveMCPAssetPolicy(p identity.Principal, asset Asset) bool {
	if p.SubjectID == "" || p.IsService() {
		return false
	}
	if asset.Builtin {
		return builtinPolicyAdmin(p)
	}
	return canMaintain(p, asset) || p.IsPlatformAdmin()
}

func mapMCPAssetPolicyErr(err error) error {
	switch {
	case errors.Is(err, mcpassetpolicy.ErrNotFound):
		return ErrNotFound
	case errors.Is(err, mcpassetpolicy.ErrRevisionConflict):
		return ErrRevisionConflict
	case errors.Is(err, mcpassetpolicy.ErrInvalid):
		return ErrInvalid
	case errors.Is(err, mcpassetpolicy.ErrForbidden):
		return ErrForbidden
	default:
		return err
	}
}

// AuthorizeBuiltinAsset 检查内置资产是否可用；平台业务能力始终可用。
// 官方远端服务仍检查实时开放策略，策略缺失、关闭或读取失败均拒绝调用。
func (s *Service) AuthorizeBuiltinAsset(ctx context.Context, assetID string) error {
	policy, err := s.BuiltinMCPToolPolicy(ctx, assetID)
	if err != nil {
		return err
	}
	if !policy.Builtin || !policy.Enabled {
		return ErrForbidden
	}
	return nil
}

// AuthorizeBuiltinTool 保留真实发布工具范围，并为官方远端服务叠加实时企业策略。
// 平台能力没有额外开关；普通非内置资产返回 ErrNotFound。
func (s *Service) AuthorizeBuiltinTool(ctx context.Context, assetID, toolName string) error {
	asset, err := s.builtinPolicyAsset(ctx, assetID)
	if err != nil {
		return err
	}
	policy, err := s.BuiltinMCPToolPolicy(ctx, assetID)
	if err != nil {
		return err
	}
	if !policy.Enabled || toolName == "" || slices.Contains(policy.DeniedTools, toolName) || policy.AllowedTools != nil && !slices.Contains(policy.AllowedTools, toolName) {
		return ErrForbidden
	}
	return authorizeBuiltinPublishedTool(asset, toolName)
}

func authorizeBuiltinPublishedTool(asset Asset, toolName string) error {
	for _, release := range asset.Releases {
		remote, err := ParseRemoteMCP(release.Content)
		if err != nil {
			return err
		}
		if remote.Source.AllowedTools == nil || slices.Contains(remote.Source.AllowedTools, toolName) {
			return nil
		}
	}
	return ErrForbidden
}

func (s *Service) builtinPolicyAsset(ctx context.Context, assetID string) (Asset, error) {
	asset, err := s.loadAsset(ctx, assetID)
	if err != nil {
		return Asset{}, err
	}
	if !asset.Builtin || asset.Kind != KindMCP {
		return Asset{}, ErrNotFound
	}
	return asset, nil
}

func builtinPolicyView(asset Asset, policy BuiltinMCPPolicy) (BuiltinMCPPolicyView, error) {
	policy.AssetID, policy.Builtin = asset.ID, true
	view := BuiltinMCPPolicyView{BuiltinMCPPolicy: policy, Name: asset.Name, DisplayName: asset.DisplayName, Tools: []string{}}
	for _, release := range asset.Releases {
		remote, err := ParseRemoteMCP(release.Content)
		if err != nil {
			return BuiltinMCPPolicyView{}, err
		}
		for _, name := range remote.Source.AllowedTools {
			if !slices.Contains(view.Tools, name) {
				view.Tools = append(view.Tools, name)
			}
		}
		if release.Version == asset.LatestVersion {
			var content struct {
				Description string `json:"description"`
			}
			if err := json.Unmarshal(release.Content, &content); err != nil {
				return BuiltinMCPPolicyView{}, err
			}
			view.Description = content.Description
		}
	}
	slices.Sort(view.Tools)
	return view, nil
}

var builtinPolicyToolName = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)

func validateBuiltinPolicyTools(names, known []string) error {
	if len(names) > 1000 {
		return ErrInvalid
	}
	seen := map[string]bool{}
	for _, name := range names {
		if !builtinPolicyToolName.MatchString(name) || seen[name] || !slices.Contains(known, name) {
			return ErrInvalid
		}
		seen[name] = true
	}
	return nil
}
