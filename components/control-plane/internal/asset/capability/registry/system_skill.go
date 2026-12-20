package capabilityregistry

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	skillbundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
)

const (
	maxResolvedSystemSkills = 32
	maxResolvedSystemBytes  = 4 << 20
)

// SystemSetting 只保存平台对公开 Skill 的分类和启停状态，不复制 Skill 指令。
// 未配置的已发布 Skill 返回 revision=0、system=false、enabled=false、updatedAt=null。
type SystemSetting struct {
	CapabilityID string     `json:"capabilityId"`
	System       bool       `json:"system"`
	Enabled      bool       `json:"enabled"`
	Revision     uint64     `json:"revision"`
	UpdatedAt    *time.Time `json:"updatedAt"`
}

type SystemSettingSaveRequest struct {
	CapabilityID     string `json:"capabilityId"`
	System           bool   `json:"system"`
	Enabled          bool   `json:"enabled"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

// ResolvedSystemSkill 是当前已启用 System Skill 的精确发布快照。
// Description 和 SkillMD 均来自同一份经 Bundle Compiler 校验的 Release；Files
// 保留原始内容及可执行位供调用方物化 Skill，不表示这些文件依赖的工具已经安装。
type ResolvedSystemSkill struct {
	CapabilityID string
	Name         string
	Version      string
	SHA256       string
	Description  string
	SkillMD      string
	Files        []skillbundle.File
}

// GetSystemSetting 供已登录成员读取公开且已发布 Skill 的平台配置。
// 输入是 Registry capability ID；不存在、私有或尚未发布时返回 ErrNotFound。
func (r *Registry) GetSystemSetting(ctx context.Context, principal identity.Principal, capabilityID string) (SystemSetting, error) {
	if principal.SubjectID == "" {
		return SystemSetting{}, ErrForbidden
	}
	if capabilityID == "" {
		return SystemSetting{}, ErrInvalid
	}
	capability, err := r.metadata.Load(ctx, capabilityID)
	if err != nil {
		return SystemSetting{}, err
	}
	if !publishedPublicSkill(capability) {
		return SystemSetting{}, ErrNotFound
	}
	setting, err := r.metadata.GetSystemSetting(ctx, capabilityID)
	if errors.Is(err, ErrNotFound) {
		return SystemSetting{CapabilityID: capabilityID}, nil
	}
	return setting, err
}

// SaveSystemSetting 用 CAS 更新分类及启停；只有平台管理员可写。
// 例如 revision=0 的公开已发布 Skill 首次启用后返回 revision=1；成员写入
// 返回 ErrForbidden，旧 revision 返回 ErrRevisionConflict，均不产生配置变更。
func (r *Registry) SaveSystemSetting(ctx context.Context, principal identity.Principal, request SystemSettingSaveRequest) (SystemSetting, error) {
	if !principal.HasRole(identity.RolePlatformAdmin) {
		return SystemSetting{}, ErrForbidden
	}
	if request.CapabilityID == "" || request.Enabled && !request.System {
		return SystemSetting{}, ErrInvalid
	}
	capability, err := r.metadata.Load(ctx, request.CapabilityID)
	if err != nil {
		return SystemSetting{}, err
	}
	if !publishedPublicSkill(capability) {
		return SystemSetting{}, ErrNotFound
	}
	if request.Enabled {
		version := capability.Tags["latest"]
		if release, found := releaseByVersion(capability.Releases, version); !found || release.YankedAt != nil || release.SHA256 == "" {
			return SystemSetting{}, ErrInvalid
		}
	}
	now := r.now().UTC()
	setting := SystemSetting{CapabilityID: request.CapabilityID, System: request.System, Enabled: request.Enabled, Revision: request.ExpectedRevision + 1, UpdatedAt: &now}
	if err := r.metadata.SaveSystemSetting(ctx, setting, request.ExpectedRevision); err != nil {
		return SystemSetting{}, err
	}
	return setting, nil
}

// ResolveSystemSkills 为当前 Workspace 成员解析每项启用配置的 latest Release。
// 返回 ID、精确版本、digest、真实 SKILL.md 与文件树；调用方须在 Turn/Task
// 创建时持久化这些结果，不能在重试时再次跟随 latest。启用项缺失、被撤销或
// Bundle 损坏时直接失败，避免向模型宣称未物化的 Skill 可用。
func (r *Registry) ResolveSystemSkills(ctx context.Context, principal identity.Principal, workspaceID string) ([]ResolvedSystemSkill, error) {
	if workspaceID == "" || !principal.CanAccessWorkspace(workspaceID) {
		return nil, ErrForbidden
	}
	settings, err := r.metadata.ListEnabledSystemSettings(ctx)
	if err != nil {
		return nil, err
	}
	if len(settings) > maxResolvedSystemSkills {
		return nil, fmt.Errorf("resolve System Skills: %w: maximum 32 enabled Skills", ErrInvalid)
	}
	result := make([]ResolvedSystemSkill, 0, len(settings))
	totalBytes := 0
	for _, setting := range settings {
		capability, loadErr := r.metadata.Load(ctx, setting.CapabilityID)
		if loadErr != nil {
			return nil, fmt.Errorf("resolve System Skill %s: %w", setting.CapabilityID, loadErr)
		}
		if !publishedPublicSkill(capability) {
			return nil, fmt.Errorf("resolve System Skill %s: %w", setting.CapabilityID, ErrNotFound)
		}
		version := capability.Tags["latest"]
		if version == "" {
			return nil, fmt.Errorf("resolve System Skill %s: %w", setting.CapabilityID, ErrNotFound)
		}
		_, release, compiled, openErr := r.openImmutableSkillBundle(ctx, principal, ReleaseBundleRequest{WorkspaceID: workspaceID, CapabilityID: capability.ID, Version: version}, true)
		if openErr != nil {
			return nil, fmt.Errorf("resolve System Skill %s@%s: %w", capability.ID, version, openErr)
		}
		var document string
		for _, file := range compiled.Files {
			if file.Path == "SKILL.md" && file.Mode.IsRegular() {
				document = string(file.Content)
				break
			}
		}
		if document == "" {
			return nil, fmt.Errorf("resolve System Skill %s@%s: %w", capability.ID, version, ErrInvalid)
		}
		for _, file := range compiled.Files {
			if file.Mode.IsRegular() {
				totalBytes += len(file.Content)
			}
		}
		if totalBytes > maxResolvedSystemBytes {
			return nil, fmt.Errorf("resolve System Skills: %w: combined Bundle content exceeds 4 MiB", ErrInvalid)
		}
		result = append(result, ResolvedSystemSkill{CapabilityID: capability.ID, Name: capability.Name, Version: release.Version, SHA256: release.SHA256, Description: compiled.Metadata.Description, SkillMD: document, Files: cloneSkillBundleFiles(compiled.Files)})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result, nil
}

func publishedPublicSkill(capability Capability) bool {
	return capability.Scope == ScopePublic && capability.Kind == KindSkill && len(capability.Releases) > 0
}
