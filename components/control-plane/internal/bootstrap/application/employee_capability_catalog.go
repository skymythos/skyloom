package application

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/versioned"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// employeeCapabilityAssetReader 是员工能力目录需要的 Marketplace 只读端口。
type employeeCapabilityAssetReader interface {
	Search(context.Context, identity.Principal, assetlibrary.SearchRequest) (assetlibrary.SearchResult, error)
	Get(context.Context, identity.Principal, string) (assetlibrary.Asset, error)
	ResolveCapability(context.Context, identity.Principal, string, automation.CapabilityRef) (assetlibrary.ResolvedCapability, error)
}

// employeeCapabilityCatalog 只组合现有 Capability Registry 与 Marketplace 读取边界，
// 不复制授权规则，也不在源码中维护能力清单。
type employeeCapabilityCatalog struct {
	registry  managedCapabilityRegistry
	assets    employeeCapabilityAssetReader
	validator managedRoleCapabilities
}

func newEmployeeCapabilityCatalog(registry managedCapabilityRegistry, assets employeeCapabilityAssetReader) employeeCapabilityCatalog {
	return employeeCapabilityCatalog{registry: registry, assets: assets, validator: managedRoleCapabilities{registry: registry, assets: assets}}
}

// SearchEmployeeCapabilities 返回当前用户可见、已发布且可被新员工引用的目录项；
// 无匹配时返回空候选，不把读取失败伪装成空结果。
func (catalog employeeCapabilityCatalog) SearchEmployeeCapabilities(ctx context.Context, principal identity.Principal, request workspaceagent.EmployeeCapabilitySearchRequest) ([]workspaceagent.EmployeeCapabilityCandidate, error) {
	request.Query, request.Kind = strings.TrimSpace(request.Query), strings.TrimSpace(request.Kind)
	if err := validateEmployeeCapabilitySearch(principal, request); err != nil {
		return nil, err
	}
	candidates := []workspaceagent.EmployeeCapabilityCandidate{}
	for _, kind := range employeeCapabilitySearchKinds(request.Kind) {
		values, err := catalog.searchEmployeeCapabilityKind(ctx, principal, request.WorkspaceID, kind, request.Query, request.Limit)
		if err != nil {
			return nil, err
		}
		candidates = append(candidates, values...)
	}
	return limitEmployeeCapabilityCandidates(rankEmployeeCapabilityCandidates(candidates), request.Limit), nil
}

func validateEmployeeCapabilitySearch(principal identity.Principal, request workspaceagent.EmployeeCapabilitySearchRequest) error {
	if principal.SubjectID == "" || request.WorkspaceID == "" || !principal.CanAccessWorkspace(request.WorkspaceID) {
		return workspaceagent.ErrQueryToolAuthorization
	}
	if request.Query == "" || utf8.RuneCountInString(request.Query) > 200 || request.Limit < 0 || request.Limit > 20 || !validEmployeeCapabilityQueryKind(request.Kind) {
		return workspaceagent.ErrInvalidQueryTool
	}
	return nil
}

func employeeCapabilitySearchKinds(kind string) []string {
	if kind != "" {
		return []string{kind}
	}
	return []string{"skill", "mcp", "agent"}
}

func (catalog employeeCapabilityCatalog) searchEmployeeCapabilityKind(ctx context.Context, principal identity.Principal, workspaceID, kind, query string, limit int) ([]workspaceagent.EmployeeCapabilityCandidate, error) {
	if kind == "agent" {
		return catalog.searchPublishedAgents(ctx, principal, workspaceID, query, limit)
	}
	return catalog.searchCapabilityKind(ctx, principal, workspaceID, kind, query, limit)
}

func limitEmployeeCapabilityCandidates(values []workspaceagent.EmployeeCapabilityCandidate, limit int) []workspaceagent.EmployeeCapabilityCandidate {
	if limit == 0 {
		limit = 10
	}
	if len(values) > limit {
		return values[:limit]
	}
	return values
}

// GetEmployeeCapability 精确读取一个目录项。Skill/MCP 会重新校验可见性、版本和摘要；
// 已发布员工按 Marketplace assetId 读取，并只返回当前仍可选取的能力引用。
func (catalog employeeCapabilityCatalog) GetEmployeeCapability(ctx context.Context, principal identity.Principal, request workspaceagent.EmployeeCapabilityGetRequest) (workspaceagent.EmployeeCapabilityCandidate, error) {
	request.Kind, request.Name = strings.TrimSpace(request.Kind), strings.TrimSpace(request.Name)
	request.Version, request.Digest, request.AssetID = strings.TrimSpace(request.Version), strings.TrimSpace(request.Digest), strings.TrimSpace(request.AssetID)
	if err := validateEmployeeCapabilityGet(principal, request); err != nil {
		return workspaceagent.EmployeeCapabilityCandidate{}, err
	}
	if request.Kind == "agent" {
		return catalog.getPublishedAgent(ctx, principal, request)
	}
	return catalog.getManagedCapability(ctx, principal, request)
}

func validateEmployeeCapabilityGet(principal identity.Principal, request workspaceagent.EmployeeCapabilityGetRequest) error {
	if principal.SubjectID == "" || request.WorkspaceID == "" || !principal.CanAccessWorkspace(request.WorkspaceID) {
		return workspaceagent.ErrQueryToolAuthorization
	}
	switch request.Kind {
	case "agent":
		if request.AssetID == "" {
			return workspaceagent.ErrInvalidQueryTool
		}
	case "skill", "mcp":
		if request.Name == "" || request.Version == "" || request.Digest == "" {
			return workspaceagent.ErrInvalidQueryTool
		}
	default:
		return workspaceagent.ErrInvalidQueryTool
	}
	return nil
}

func (catalog employeeCapabilityCatalog) getPublishedAgent(ctx context.Context, principal identity.Principal, request workspaceagent.EmployeeCapabilityGetRequest) (workspaceagent.EmployeeCapabilityCandidate, error) {
	if catalog.assets == nil {
		return workspaceagent.EmployeeCapabilityCandidate{}, workspaceagent.ErrInvalidQueryTool
	}
	asset, err := catalog.assets.Get(ctx, principal, request.AssetID)
	if errors.Is(err, assetlibrary.ErrNotFound) || errors.Is(err, assetlibrary.ErrForbidden) {
		return workspaceagent.EmployeeCapabilityCandidate{}, workspaceagent.ErrQueryToolUnavailable
	}
	if err != nil {
		return workspaceagent.EmployeeCapabilityCandidate{}, mapEmployeeCapabilityQueryError(err)
	}
	value, ok, err := catalog.publishedAgentCandidate(ctx, principal, request.WorkspaceID, asset, true)
	if err != nil {
		return workspaceagent.EmployeeCapabilityCandidate{}, err
	}
	if !ok {
		return workspaceagent.EmployeeCapabilityCandidate{}, workspaceagent.ErrQueryToolUnavailable
	}
	return value, nil
}

func (catalog employeeCapabilityCatalog) getManagedCapability(ctx context.Context, principal identity.Principal, request workspaceagent.EmployeeCapabilityGetRequest) (workspaceagent.EmployeeCapabilityCandidate, error) {
	ref := assetlibrary.ManagedCapabilityReference{Kind: request.Kind, Name: request.Name, Version: request.Version, Digest: request.Digest, AssetID: request.AssetID}
	value, ok, err := catalog.managedReferenceCandidate(ctx, principal, request.WorkspaceID, ref)
	if err != nil {
		return workspaceagent.EmployeeCapabilityCandidate{}, err
	}
	if !ok {
		return workspaceagent.EmployeeCapabilityCandidate{}, workspaceagent.ErrQueryToolUnavailable
	}
	return value, nil
}

func (catalog employeeCapabilityCatalog) searchCapabilityKind(ctx context.Context, principal identity.Principal, workspaceID, kind, query string, limit int) ([]workspaceagent.EmployeeCapabilityCandidate, error) {
	candidates := []workspaceagent.EmployeeCapabilityCandidate{}
	if catalog.registry != nil {
		values, err := catalog.searchRegistryCapabilities(ctx, principal, workspaceID, kind, query)
		if err != nil {
			return nil, err
		}
		candidates = append(candidates, values...)
	}
	if catalog.assets != nil {
		values, err := catalog.searchMarketplaceCapabilities(ctx, principal, workspaceID, kind, query, limit)
		if err != nil {
			return nil, err
		}
		candidates = append(candidates, values...)
	}
	return candidates, nil
}

func (catalog employeeCapabilityCatalog) searchRegistryCapabilities(ctx context.Context, principal identity.Principal, workspaceID, kind, query string) ([]workspaceagent.EmployeeCapabilityCandidate, error) {
	values, err := catalog.registry.List(ctx, principal, capabilityregistry.ListRequest{WorkspaceID: workspaceID, Kind: capabilityregistry.Kind(kind), IncludeDeprecated: true})
	if err != nil {
		return nil, mapEmployeeCapabilityQueryError(err)
	}
	candidates := []workspaceagent.EmployeeCapabilityCandidate{}
	for _, value := range values {
		if !registryCapabilityMatchesQuery(value.Name, value.DisplayName, query) {
			continue
		}
		release, ok := selectableCapabilityRelease(value)
		if !ok {
			continue
		}
		candidate, ok, err := catalog.managedReferenceCandidate(ctx, principal, workspaceID, assetlibrary.ManagedCapabilityReference{Kind: kind, Name: value.Name, Version: release.Version, Digest: release.SHA256})
		if err != nil {
			return nil, err
		}
		if ok {
			candidates = append(candidates, candidate)
		}
	}
	return candidates, nil
}

func registryCapabilityMatchesQuery(name, displayName, query string) bool {
	haystack := strings.ToLower(name + " " + displayName)
	for _, term := range strings.FieldsFunc(strings.ToLower(query), func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune(",，、/|+;；", r)
	}) {
		if strings.Contains(haystack, term) {
			return true
		}
	}
	return false
}

func (catalog employeeCapabilityCatalog) searchMarketplaceCapabilities(ctx context.Context, principal identity.Principal, workspaceID, kind, query string, limit int) ([]workspaceagent.EmployeeCapabilityCandidate, error) {
	result, err := catalog.assets.Search(ctx, principal, assetlibrary.SearchRequest{WorkspaceID: workspaceID, Kind: assetlibrary.Kind(kind), Query: query, Limit: limit})
	if err != nil {
		return nil, mapEmployeeCapabilityQueryError(err)
	}
	candidates := []workspaceagent.EmployeeCapabilityCandidate{}
	for _, match := range result.Assets {
		candidate, ok, err := catalog.marketplaceCapabilityCandidate(ctx, principal, workspaceID, kind, match)
		if err != nil {
			return nil, err
		}
		if ok {
			candidates = append(candidates, candidate)
		}
	}
	return candidates, nil
}

func (catalog employeeCapabilityCatalog) marketplaceCapabilityCandidate(ctx context.Context, principal identity.Principal, workspaceID, kind string, match assetlibrary.AssetSearchMatch) (workspaceagent.EmployeeCapabilityCandidate, bool, error) {
	asset, err := catalog.assets.Get(ctx, principal, match.ID)
	if errors.Is(err, assetlibrary.ErrNotFound) || errors.Is(err, assetlibrary.ErrForbidden) {
		return workspaceagent.EmployeeCapabilityCandidate{}, false, nil
	}
	if err != nil {
		return workspaceagent.EmployeeCapabilityCandidate{}, false, mapEmployeeCapabilityQueryError(err)
	}
	release, ok := selectableAssetRelease(asset)
	if !ok || asset.RegistryCapabilityID != "" || asset.Kind != assetlibrary.Kind(kind) || asset.Status != assetlibrary.StatusActive {
		return workspaceagent.EmployeeCapabilityCandidate{}, false, nil
	}
	candidate, ok, err := catalog.managedReferenceCandidate(ctx, principal, workspaceID, assetlibrary.ManagedCapabilityReference{Kind: kind, Name: asset.Name, Version: release.Version, Digest: release.Digest, AssetID: asset.ID})
	if err != nil {
		return workspaceagent.EmployeeCapabilityCandidate{}, false, err
	}
	return candidate, ok, nil
}

// managedReferenceCandidate 用当前 Principal 重新验证一个精确引用，并投影目录展示
// 字段。任何伪造、不可见、未发布、下架或弃用引用都返回 false。
func validEmployeeCapabilityQueryKind(kind string) bool {
	return kind == "" || kind == "skill" || kind == "mcp" || kind == "agent"
}

func selectableCapabilityRelease(capability capabilityregistry.Capability) (capabilityregistry.Release, bool) {
	releases := make([]capabilityregistry.Release, 0, len(capability.Releases))
	for _, release := range capability.Releases {
		if release.DeprecatedAt != nil || release.YankedAt != nil || !versioned.ValidSemVer(release.Version) {
			continue
		}
		if _, ok := canonicalEmployeeCapabilityDigest(release.SHA256); !ok {
			continue
		}
		releases = append(releases, release)
	}
	if len(releases) == 0 {
		return capabilityregistry.Release{}, false
	}
	for _, release := range releases {
		if release.Version == capability.Tags["latest"] {
			return release, true
		}
	}
	return releases[0], true
}

func selectableAssetRelease(asset assetlibrary.Asset) (assetlibrary.Release, bool) {
	if asset.LatestVersion == "" || !versioned.ValidSemVer(asset.LatestVersion) {
		return assetlibrary.Release{}, false
	}
	release, ok := assetReleaseVersion(asset, asset.LatestVersion)
	return release, ok
}

func assetReleaseVersion(asset assetlibrary.Asset, version string) (assetlibrary.Release, bool) {
	for _, release := range asset.Releases {
		if release.Version == version {
			return release, true
		}
	}
	return assetlibrary.Release{}, false
}

func assetCapabilityDescription(kind string, content json.RawMessage) string {
	switch kind {
	case "skill":
		if value, err := assetlibrary.ParsePackageContent(content); err == nil {
			return strings.TrimSpace(value.Description)
		}
	case "mcp":
		var value struct {
			Description string `json:"description"`
		}
		if json.Unmarshal(content, &value) == nil {
			return strings.TrimSpace(value.Description)
		}
	}
	return ""
}

func canonicalEmployeeCapabilityDigest(value string) (string, bool) {
	value = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(value), "sha256:"))
	if len(value) != 64 {
		return "", false
	}
	if _, err := hex.DecodeString(value); err != nil {
		return "", false
	}
	return "sha256:" + value, true
}

func rankEmployeeCapabilityCandidates(values []workspaceagent.EmployeeCapabilityCandidate) []workspaceagent.EmployeeCapabilityCandidate {
	best := map[string]workspaceagent.EmployeeCapabilityCandidate{}
	for _, value := range values {
		key := employeeCapabilityCandidateKey(value)
		existing, found := best[key]
		if !found || employeeCapabilityCandidatePriority(value) < employeeCapabilityCandidatePriority(existing) {
			best[key] = value
		}
	}
	result := make([]workspaceagent.EmployeeCapabilityCandidate, 0, len(best))
	for _, value := range best {
		result = append(result, value)
	}
	sort.SliceStable(result, func(i, j int) bool {
		if result[i].Kind != result[j].Kind {
			return result[i].Kind < result[j].Kind
		}
		left, right := firstNonEmpty(result[i].DisplayName, result[i].Name), firstNonEmpty(result[j].DisplayName, result[j].Name)
		if left != right {
			return left < right
		}
		if result[i].Name != result[j].Name {
			return result[i].Name < result[j].Name
		}
		return result[i].AssetID < result[j].AssetID
	})
	return result
}

// 同一 Skill 名称只能有一个选择；MCP 可以按不同 assetId 并存；员工按 assetId 去重。
func employeeCapabilityCandidateKey(value workspaceagent.EmployeeCapabilityCandidate) string {
	switch value.Kind {
	case "skill":
		return "skill\x00" + value.Name
	case "agent":
		return "agent\x00" + value.AssetID
	default:
		if value.AssetID != "" {
			return "mcp\x00asset\x00" + value.AssetID
		}
		return "mcp\x00name\x00" + value.Name
	}
}

func employeeCapabilityCandidatePriority(value workspaceagent.EmployeeCapabilityCandidate) int {
	priority := 1
	if value.AssetID != "" {
		priority = 0
	}
	switch value.Scope {
	case "workspace_private", "workspace":
		priority += 10
	default:
		priority += 20
	}
	return priority
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func mapEmployeeCapabilityQueryError(err error) error {
	switch {
	case errors.Is(err, capabilityregistry.ErrForbidden), errors.Is(err, assetlibrary.ErrForbidden):
		return workspaceagent.ErrQueryToolAuthorization
	case errors.Is(err, capabilityregistry.ErrInvalid), errors.Is(err, assetlibrary.ErrInvalid):
		return workspaceagent.ErrInvalidQueryTool
	case errors.Is(err, capabilityregistry.ErrNotFound), errors.Is(err, assetlibrary.ErrNotFound):
		return workspaceagent.ErrQueryToolUnavailable
	default:
		return fmt.Errorf("query employee capability catalog: %w", err)
	}
}

var _ workspaceagent.EmployeeCapabilityCatalog = employeeCapabilityCatalog{}
