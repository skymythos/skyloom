package application

import (
	"context"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	skillbundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
)

const (
	previewSkillBytes     = 64 << 10
	previewSkillFileBytes = 32 << 10
)

// employeePreviewSkillReader 只读取调用者可见的已发布 Skill，不保存或发布任何内容。
type employeePreviewSkillReader interface {
	List(context.Context, identity.Principal, capabilityregistry.ListRequest) ([]capabilityregistry.Capability, error)
	GetInstallableSkillBundle(context.Context, identity.Principal, capabilityregistry.ReleaseBundleRequest) (capabilityregistry.InstallableSkillBundle, error)
}

// employeePreview 用创建草稿执行一次不落库的真实模型试做。
// MCP 和角色编排当前没有接入该一次性调用，必须在结果中逐项标为未连接。
type employeePreview struct {
	runtime         agentruntime.Runtime
	models          platformAssistantModels
	skills          employeePreviewSkillReader
	runtimeSettings workspaceagent.TurnTimeoutProvider
}

func (p employeePreview) Preview(ctx context.Context, principal identity.Principal, request employee.PreviewRequest) (employee.PreviewResult, error) {
	skillText, dependencies, limitations := p.previewSkills(ctx, principal, request)
	system := previewSystemPrompt(request, skillText)
	output, model, err := employeeAnalysis{runtime: p.runtime, models: p.models, runtimeSettings: p.runtimeSettings}.runEmployeeText(ctx, principal, request.WorkspaceID, system, request.Prompt, previewModelRef(request.Configuration.DefaultModel))
	if err != nil {
		return employee.PreviewResult{}, err
	}
	dependencies = append([]employee.PreviewDependency{{Kind: "model", Name: model, Status: "connected"}}, dependencies...)
	return employee.PreviewResult{Output: output, Model: model, Dependencies: dependencies, Limitations: limitations}, nil
}

// previewSkills 逐项读取 Skill 正文；单个 Skill 不可用只降级该项，不伪造已接入。
func (p employeePreview) previewSkills(ctx context.Context, principal identity.Principal, request employee.PreviewRequest) (string, []employee.PreviewDependency, []string) {
	dependencies := []employee.PreviewDependency{}
	limitations := []string{}
	parts := []string{}
	for _, ref := range request.Configuration.Capabilities {
		if ref.Kind == "mcp" {
			dependencies = append(dependencies, employee.PreviewDependency{Kind: "mcp", Name: ref.Name, Version: ref.Version, Status: "not_connected", Reason: "mcp_not_connected"})
			limitations = appendPreviewLimit(limitations, "mcp_not_connected")
			continue
		}
		if ref.Kind != "skill" {
			continue
		}
		text, dependency := p.previewSkill(ctx, principal, request.WorkspaceID, ref)
		dependencies = append(dependencies, dependency)
		if text != "" {
			parts = append(parts, text)
		}
		if dependency.Status != "connected" {
			limitations = appendPreviewLimit(limitations, "skill_unavailable")
		}
	}
	if len(request.Configuration.Roles) > 0 {
		limitations = appendPreviewLimit(limitations, "roles_not_connected")
	}
	body := strings.Join(parts, "\n\n")
	if len(body) > previewSkillBytes {
		body = truncatePreviewText(body, previewSkillBytes)
		limitations = appendPreviewLimit(limitations, "skill_content_truncated")
	}
	return body, dependencies, limitations
}

func (p employeePreview) previewSkill(ctx context.Context, principal identity.Principal, workspaceID string, ref employee.CapabilityRef) (string, employee.PreviewDependency) {
	dependency := employee.PreviewDependency{Kind: "skill", Name: ref.Name, Version: ref.Version, Status: "unavailable"}
	if workspaceID == "" {
		dependency.Reason = "workspace_required"
		return "", dependency
	}
	if p.skills == nil {
		dependency.Reason = "skill_registry_unavailable"
		return "", dependency
	}
	id, err := p.previewSkillID(ctx, principal, workspaceID, ref)
	if err != nil {
		dependency.Reason = previewSkillReason(err)
		return "", dependency
	}
	bundle, err := p.skills.GetInstallableSkillBundle(ctx, principal, capabilityregistry.ReleaseBundleRequest{WorkspaceID: workspaceID, CapabilityID: id, Version: ref.Version})
	if err != nil {
		dependency.Reason = previewSkillReason(err)
		return "", dependency
	}
	if ref.Digest != "" && ref.Digest != "sha256:"+bundle.SHA256 {
		dependency.Reason = "skill_digest_mismatch"
		return "", dependency
	}
	text := previewSkillFiles(ref, bundle.Files)
	if text == "" {
		dependency.Reason = "skill_content_empty"
		return "", dependency
	}
	dependency.Status = "connected"
	return text, dependency
}

// previewSkillID 优先使用精确资产身份；旧引用缺少 assetId 时按名称和固定版本重新定位。
func (p employeePreview) previewSkillID(ctx context.Context, principal identity.Principal, workspaceID string, ref employee.CapabilityRef) (string, error) {
	if strings.TrimSpace(ref.AssetID) != "" {
		return ref.AssetID, nil
	}
	items, err := p.skills.List(ctx, principal, capabilityregistry.ListRequest{WorkspaceID: workspaceID, Kind: capabilityregistry.KindSkill, IncludeDeprecated: true, IncludeInternal: true})
	if err != nil {
		return "", err
	}
	for _, item := range items {
		if item.Name != ref.Name {
			continue
		}
		for _, release := range item.Releases {
			if release.Version == ref.Version && release.YankedAt == nil {
				return item.ID, nil
			}
		}
	}
	return "", capabilityregistry.ErrNotFound
}

func previewSkillFiles(ref employee.CapabilityRef, files []skillbundle.File) string {
	parts := []string{}
	for _, file := range files {
		if !file.Mode.IsRegular() || len(file.Content) == 0 || len(file.Content) > previewSkillFileBytes || !utf8.Valid(file.Content) {
			continue
		}
		parts = append(parts, "### "+file.Path+"\n"+string(file.Content))
	}
	if len(parts) == 0 {
		return ""
	}
	return "## Skill " + ref.Name + "@" + ref.Version + "\n" + strings.Join(parts, "\n\n")
}

func previewSystemPrompt(request employee.PreviewRequest, skills string) string {
	parts := []string{strings.TrimSpace(request.Configuration.Instructions)}
	if responsibility := strings.TrimSpace(request.Configuration.Responsibility); responsibility != "" {
		parts = append(parts, "职责："+responsibility)
	}
	if skills != "" {
		parts = append(parts, "可用 Skill 内容：\n"+skills)
	}
	return strings.Join(parts, "\n\n")
}

func previewModelRef(ref *employee.ModelRef) *workspaceagent.ModelRef {
	if ref == nil {
		return nil
	}
	return &workspaceagent.ModelRef{GatewayID: ref.GatewayID, Model: ref.Model}
}

func previewSkillReason(err error) string {
	switch {
	case errors.Is(err, capabilityregistry.ErrForbidden):
		return "skill_forbidden"
	case errors.Is(err, capabilityregistry.ErrNotFound):
		return "skill_not_found"
	case errors.Is(err, capabilityregistry.ErrYanked):
		return "skill_yanked"
	case errors.Is(err, capabilityregistry.ErrInvalid):
		return "skill_invalid"
	default:
		return "skill_unavailable"
	}
}

func appendPreviewLimit(limits []string, value string) []string {
	if slices.Contains(limits, value) {
		return limits
	}
	return append(limits, value)
}

func truncatePreviewText(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(value[cut]) {
		cut--
	}
	return value[:cut]
}
