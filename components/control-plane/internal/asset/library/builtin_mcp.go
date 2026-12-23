package assetlibrary

import (
	"context"
	"encoding/json"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/mcpgateway"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/google/uuid"
)

// BuiltinMCPDefinition 是启动装配时提供的可信 MCP 预配置。ID 必须是固定 UUID；
// 同一 ID 的 Releases 列出要保留的全部不可变版本，而不是只列最新版本。
type BuiltinMCPDefinition struct {
	ID          string
	Name        string
	DisplayName string
	Releases    []BuiltinMCPRelease
}

type BuiltinMCPRelease struct {
	Version string
	// Description 随每个版本冻结，升级包说明不能重算旧发布摘要。
	Description  string
	AllowedTools []string
	// Source 为空时使用平台业务工具；外部预配置复用现有 Source 校验和 Gateway。
	Source *api.Source
}

var (
	builtinPublishedAt           = time.Unix(0, 0).UTC()
	builtinMCPDisplayNamePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,62}$`)
)

// SetBuiltinMCPs 安装进程内只读目录。合法定义 → 稳定的 public Asset 与 Release；
// 非法或与已安装目录不同的重复调用 → ErrInvalid，现有目录保持不变。
// 它只应在服务接收请求前调用，不读写持久化仓库。
func (s *Service) SetBuiltinMCPs(definitions []BuiltinMCPDefinition) error {
	if s == nil || s.repository == nil {
		return ErrInvalid
	}
	catalog, err := newBuiltinCatalog(definitions)
	if err != nil {
		return err
	}
	if installed, ok := s.repository.(*builtinRepository); ok {
		if reflect.DeepEqual(installed.byID, catalog.byID) {
			return nil
		}
		return ErrInvalid
	}
	catalog.Repository = s.repository
	s.repository = catalog
	return nil
}

type builtinRepository struct {
	Repository
	byID   map[string]Asset
	byName map[string]string
}

func newBuiltinCatalog(definitions []BuiltinMCPDefinition) (*builtinRepository, error) {
	catalog := &builtinRepository{byID: make(map[string]Asset, len(definitions)), byName: make(map[string]string, len(definitions))}
	for _, definition := range definitions {
		asset, err := builtinMCPAsset(definition)
		if err != nil || catalog.byID[asset.ID].ID != "" || catalog.byName[asset.Name] != "" {
			return nil, ErrInvalid
		}
		catalog.byID[asset.ID] = asset
		catalog.byName[asset.Name] = asset.ID
	}
	return catalog, nil
}

func builtinMCPAsset(definition BuiltinMCPDefinition) (Asset, error) {
	id, err := uuid.Parse(definition.ID)
	if err != nil || id.String() != definition.ID || !namePattern.MatchString(definition.Name) ||
		!builtinMCPDisplayNamePattern.MatchString(definition.DisplayName) || len(definition.Releases) == 0 {
		return Asset{}, ErrInvalid
	}
	asset := Asset{
		ID: definition.ID, Kind: KindMCP, Name: definition.Name, DisplayName: definition.DisplayName,
		Scope: ScopePublic, Status: StatusActive, Builtin: true, MaintainerUserIDs: []string{},
		Releases: make([]Release, 0, len(definition.Releases)), CreatedAt: builtinPublishedAt, UpdatedAt: builtinPublishedAt,
	}
	for _, entry := range definition.Releases {
		if !validBuiltinVersion(entry.Version) || asset.hasVersion(entry.Version) {
			return Asset{}, ErrInvalid
		}
		content, digest, err := builtinMCPContent(definition, entry)
		if err != nil {
			return Asset{}, err
		}
		asset.Releases = append(asset.Releases, Release{
			ID: uuid.NewSHA1(id, []byte("builtin-mcp-release:"+entry.Version)).String(), AssetID: asset.ID,
			Version: entry.Version, Scope: ScopePublic, Content: content, Digest: digest,
			PublishedAt: builtinPublishedAt,
		})
	}
	slices.SortFunc(asset.Releases, func(left, right Release) int { return compareBuiltinVersions(left.Version, right.Version) })
	asset.LatestVersion = asset.Releases[len(asset.Releases)-1].Version
	return asset, nil
}

func builtinMCPContent(definition BuiltinMCPDefinition, entry BuiltinMCPRelease) (json.RawMessage, string, error) {
	if entry.Source == nil {
		return nil, "", ErrInvalid
	}
	source := *entry.Source
	source.AllowedTools = slices.Clone(entry.AllowedTools)
	content, err := json.Marshal(mcpgateway.Definition{Description: entry.Description, Servers: map[string]api.Source{definition.Name: source}})
	if err != nil || len(content) > 2<<20 {
		return nil, "", ErrInvalid
	}
	if err := validateMCPContentWithOptions(content, defaultMCPPolicy, true); err != nil {
		return nil, "", err
	}
	return content, contentDigest(KindMCP, content), nil
}

// compareBuiltinVersions 只用于选择稳定的 latest；发布内容与 Release ID 不随排序改变。
func compareBuiltinVersions(left, right string) int {
	leftCore, leftPre, _ := strings.Cut(strings.SplitN(left, "+", 2)[0], "-")
	rightCore, rightPre, _ := strings.Cut(strings.SplitN(right, "+", 2)[0], "-")
	leftParts, rightParts := strings.Split(leftCore, "."), strings.Split(rightCore, ".")
	for i := range 3 {
		if order := compareDecimal(leftParts[i], rightParts[i]); order != 0 {
			return order
		}
	}
	if order := comparePrerelease(leftPre, rightPre); order != 0 {
		return order
	}
	return strings.Compare(left, right)
}

func comparePrerelease(leftPre, rightPre string) int {
	if leftPre == "" && rightPre != "" {
		return 1
	}
	if leftPre != "" && rightPre == "" {
		return -1
	}
	leftIDs, rightIDs := strings.Split(leftPre, "."), strings.Split(rightPre, ".")
	for i := 0; i < min(len(leftIDs), len(rightIDs)); i++ {
		if order := comparePrereleaseIdentifier(leftIDs[i], rightIDs[i]); order != 0 {
			return order
		}
	}
	if len(leftIDs) < len(rightIDs) {
		return -1
	}
	if len(leftIDs) > len(rightIDs) {
		return 1
	}
	return 0
}

func comparePrereleaseIdentifier(left, right string) int {
	leftNumeric, rightNumeric := decimalIdentifier(left), decimalIdentifier(right)
	if leftNumeric != rightNumeric {
		if leftNumeric {
			return -1
		}
		return 1
	}
	if leftNumeric {
		return compareDecimal(left, right)
	}
	return strings.Compare(left, right)
}

func validBuiltinVersion(version string) bool {
	if !semverPattern.MatchString(version) {
		return false
	}
	_, pre, _ := strings.Cut(strings.SplitN(version, "+", 2)[0], "-")
	for identifier := range strings.SplitSeq(pre, ".") {
		if decimalIdentifier(identifier) && len(identifier) > 1 && identifier[0] == '0' {
			return false
		}
	}
	return true
}

func compareDecimal(left, right string) int {
	if len(left) < len(right) {
		return -1
	}
	if len(left) > len(right) {
		return 1
	}
	return strings.Compare(left, right)
}

func decimalIdentifier(value string) bool {
	if value == "" {
		return false
	}
	for _, digit := range value {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	return true
}

func (r *builtinRepository) Get(ctx context.Context, assetID string) (Asset, error) {
	if err := ctx.Err(); err != nil {
		return Asset{}, err
	}
	if value, ok := r.byID[assetID]; ok {
		return value.clone(), nil
	}
	return r.Repository.Get(ctx, assetID)
}

func (r *builtinRepository) List(ctx context.Context, filter ListFilter) ([]Asset, error) {
	values, err := r.Repository.List(ctx, filter)
	if err != nil {
		return nil, err
	}
	if filter.Scope != ScopePublic || filter.Kind != "" && filter.Kind != KindMCP {
		return values, nil
	}
	listed := make([]Asset, 0, len(values)+len(r.byID))
	for _, value := range values {
		if _, collision := r.byID[value.ID]; collision {
			continue
		}
		listed = append(listed, value)
	}
	for _, value := range r.byID {
		listed = append(listed, value.clone())
	}
	slices.SortFunc(listed, func(left, right Asset) int {
		if byTime := right.UpdatedAt.Compare(left.UpdatedAt); byTime != 0 {
			return byTime
		}
		return strings.Compare(left.ID, right.ID)
	})
	return listed, nil
}

func (r *builtinRepository) Create(ctx context.Context, value Asset) (Asset, error) {
	if r.reserved(value) || value.Kind == KindMCP && r.byName[value.Name] != "" {
		return Asset{}, ErrForbidden
	}
	return r.Repository.Create(ctx, value)
}

func (r *builtinRepository) Save(ctx context.Context, value Asset, expectedRevision uint64, action string) (Asset, error) {
	if r.reserved(value) {
		return Asset{}, ErrForbidden
	}
	return r.Repository.Save(ctx, value, expectedRevision, action)
}

func (r *builtinRepository) reserved(value Asset) bool {
	return value.Builtin || r.byID[value.ID].ID != ""
}
