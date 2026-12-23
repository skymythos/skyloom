package assetlibrary

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// SearchRequest 按名称搜索本人、当前工作区和公开市场；Kind 为空时搜索全部市场类型。
// Query 去除首尾空白后必须为 1～200 字符；查询按空白和常见分隔符拆成词，任一词
// 命中名称或展示名即视为匹配。Limit 为零时取 20，上限为 50。
type SearchRequest struct {
	Query       string `json:"query"`
	Kind        Kind   `json:"kind,omitempty"`
	WorkspaceID string `json:"workspaceId"`
	Limit       int    `json:"limit,omitempty"`
}

// AssetSearchMatch 只返回资源定位与维护权限，不携带草稿正文或凭据。
// CanMaintain 不表示发布已经通过业务校验；公开的他人 Release 不暴露私有草稿版本和 revision。
type AssetSearchMatch struct {
	ID            string `json:"assetId"`
	Kind          Kind   `json:"kind"`
	Name          string `json:"name"`
	DisplayName   string `json:"displayName"`
	Scope         Scope  `json:"scope"`
	WorkspaceID   string `json:"workspaceId,omitempty"`
	AuthorUserID  string `json:"authorUserId"`
	Revision      uint64 `json:"revision"`
	HasDraft      bool   `json:"hasDraft"`
	CanMaintain   bool   `json:"canMaintain"`
	DraftVersion  string `json:"draftVersion,omitempty"`
	LatestVersion string `json:"latestVersion,omitempty"`
}

// SearchResult 的 Total 是截断前的可见匹配数；HasMore 为真时不能把一页候选当作唯一匹配。
type SearchResult struct {
	Assets  []AssetSearchMatch `json:"assets"`
	Total   int                `json:"total"`
	HasMore bool               `json:"hasMore"`
}

// Search 在服务端一次完成三个市场作用域的授权查询及名称匹配。
// 例如本人公开范围的未发布员工草稿仍可命中，他人的未发布公开草稿不可见；
// 任一作用域读取失败均返回错误，不用部分结果推断资源不存在或候选唯一。
func (s *Service) Search(ctx context.Context, principal identity.Principal, request SearchRequest) (SearchResult, error) {
	if err := ctx.Err(); err != nil {
		return SearchResult{}, err
	}
	request.Query, request.WorkspaceID = strings.TrimSpace(request.Query), strings.TrimSpace(request.WorkspaceID)
	if err := validateAssetSearch(principal, request); err != nil {
		return SearchResult{}, err
	}
	assets, err := s.searchVisibleAssets(ctx, principal, request)
	if err != nil {
		return SearchResult{}, err
	}
	sort.Slice(assets, func(i, j int) bool {
		left, right := assets[i], assets[j]
		if display := strings.Compare(strings.ToLower(left.DisplayName), strings.ToLower(right.DisplayName)); display != 0 {
			return display < 0
		}
		if name := strings.Compare(strings.ToLower(left.Name), strings.ToLower(right.Name)); name != 0 {
			return name < 0
		}
		return left.ID < right.ID
	})
	limit := request.Limit
	if limit == 0 {
		limit = 20
	}
	result := SearchResult{Assets: assets, Total: len(assets), HasMore: len(assets) > limit}
	if result.HasMore {
		result.Assets = assets[:limit]
	}
	return result, nil
}

func validateAssetSearch(principal identity.Principal, request SearchRequest) error {
	if request.Query == "" || utf8.RuneCountInString(request.Query) > 200 || request.Limit < 0 || request.Limit > 50 {
		return ErrInvalid
	}
	if request.Kind != "" && !validKind(request.Kind) {
		return ErrInvalid
	}
	if principal.SubjectID == "" || request.WorkspaceID == "" || !principal.CanAccessWorkspace(request.WorkspaceID) {
		return ErrForbidden
	}
	return nil
}

func (s *Service) searchVisibleAssets(ctx context.Context, principal identity.Principal, request SearchRequest) ([]AssetSearchMatch, error) {
	query := strings.ToLower(request.Query)
	seen, matches := map[string]struct{}{}, []AssetSearchMatch{}
	for _, scope := range []Scope{ScopeWorkspace, ScopePublic} {
		assets, err := s.List(ctx, principal, ListRequest{Scope: scope, Kind: request.Kind, WorkspaceID: request.WorkspaceID})
		if err != nil {
			return nil, fmt.Errorf("search %s assets: %w", scope, err)
		}
		for _, asset := range assets {
			if _, duplicate := seen[asset.ID]; duplicate || !matchesAssetSearch(asset, query) {
				continue
			}
			seen[asset.ID] = struct{}{}
			matches = append(matches, projectAssetSearch(principal, asset))
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return matches, nil
}

func matchesAssetSearch(asset Asset, query string) bool {
	if asset.Status != StatusActive || asset.Kind == KindAgent && !IsManagedRoleAsset(asset) {
		return false
	}
	haystack := strings.ToLower(asset.Name + " " + asset.DisplayName)
	for _, token := range searchTokens(query) {
		if strings.Contains(haystack, token) {
			return true
		}
	}
	return false
}

// searchTokens 把查询拆成词。调用方常把多个同义词或复合短语放进同一次查询，
// 例如 "weather 天气 API"；逐词匹配避免整串落空。只按空白和短语分隔符切分，
// 保留连字符与下划线，子串语义不变。
func searchTokens(query string) []string {
	return strings.FieldsFunc(strings.ToLower(query), func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune(",，、/|+;；", r)
	})
}

func projectAssetSearch(principal identity.Principal, asset Asset) AssetSearchMatch {
	match := AssetSearchMatch{ID: asset.ID, Kind: asset.Kind, Name: asset.Name, DisplayName: asset.DisplayName, Scope: asset.Scope, AuthorUserID: asset.AuthorUserID, Revision: asset.Revision, HasDraft: asset.Draft != nil, CanMaintain: asset.RegistryCapabilityID == "" && canMaintain(principal, asset), LatestVersion: asset.LatestVersion}
	if asset.Scope == ScopeWorkspace {
		match.WorkspaceID = asset.MaintenanceWorkspaceID
	}
	if asset.Kind == KindAgent && asset.Draft != nil {
		if parsed, err := ParseAgentContent(asset.Draft.Content); err == nil && parsed.ManagedRole != nil {
			match.DraftVersion = parsed.ManagedRole.Version
		}
	}
	return match
}
