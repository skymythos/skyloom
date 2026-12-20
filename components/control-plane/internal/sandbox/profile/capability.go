package environmentconfig

import (
	"context"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

var (
	capabilityName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)
	platformName   = regexp.MustCompile(`^[a-z0-9]+/[a-z0-9]+$`)
)

// PlatformAny 表示 CLI 包可以在任何 Worker 平台上运行。
const PlatformAny = "any"

// ResolvedCapability 是 Marketplace 对一个能力引用的解析结果。Name 是资产名称，
// Digest 是发布的 64 位十六进制摘要，Platform 只用于 CLI（any 或 GOOS/GOARCH）。
type ResolvedCapability struct {
	Ref      automation.CapabilityRef
	Name     string
	Digest   string
	Platform string
}

// CapabilityCatalog 在 Marketplace 中解析一个能力引用。资产或版本不存在时返回 ErrInvalid
// 或 ErrNotFound，工作区不可见时返回 ErrForbidden。
type CapabilityCatalog interface {
	ResolveCapability(ctx context.Context, p iam.Principal, workspaceID string, ref automation.CapabilityRef) (ResolvedCapability, error)
}

// SetCapabilityResolver 安装环境能力清单使用的 Marketplace 解析器。
func (s *Service) SetCapabilityResolver(catalog CapabilityCatalog) error {
	if s == nil || catalog == nil {
		return ErrInvalid
	}
	s.catalog = catalog
	return nil
}

// resolveCapabilities 规范化并锁定环境的能力清单。每一项都通过 Marketplace 解析，
// Name、Digest 和 Platform 只取解析结果，不取客户端的值。同一资产只能出现一次。
func (s *Service) resolveCapabilities(ctx context.Context, p iam.Principal, workspaceID string, in []Capability) ([]Capability, error) {
	if len(in) == 0 {
		return nil, nil
	}
	if len(in) > MaxCapabilities {
		return nil, fmt.Errorf("%w: at most %d capabilities", ErrInvalid, MaxCapabilities)
	}
	if s.catalog == nil {
		return nil, ErrUnavailable
	}
	out := make([]Capability, 0, len(in))
	seen := map[string]bool{}
	for _, requested := range in {
		resolved, err := s.resolveCapability(ctx, p, workspaceID, requested)
		if err != nil {
			return nil, err
		}
		asset, _, _ := strings.Cut(resolved.Ref, "@")
		if seen[asset] {
			return nil, fmt.Errorf("%w: capability %s is listed twice", ErrInvalid, asset)
		}
		seen[asset] = true
		out = append(out, resolved)
	}
	return out, nil
}

// resolveCapability 解析一项能力。环境属于工作区时按环境的工作区解析；
// 平台级环境沿用客户端给出的工作区。
func (s *Service) resolveCapability(ctx context.Context, p iam.Principal, workspaceID string, requested Capability) (Capability, error) {
	raw := strings.TrimSpace(requested.Ref)
	ref, err := automation.ParseCapabilityRef(raw)
	kind := strings.TrimSpace(requested.Kind)
	if err != nil || (kind != "" && kind != ref.Kind) {
		return Capability{}, fmt.Errorf("%w: capability ref %q", ErrInvalid, raw)
	}
	scope := workspaceID
	if scope == "" {
		scope = strings.TrimSpace(requested.WorkspaceID)
	}
	resolved, err := s.catalog.ResolveCapability(ctx, p, scope, ref)
	if err != nil {
		return Capability{}, fmt.Errorf("%w: capability %s", err, raw)
	}
	if !validResolution(ref, resolved) {
		return Capability{}, fmt.Errorf("%w: capability %s resolved without name, digest or platform", ErrInvalid, raw)
	}
	capability := Capability{Kind: ref.Kind, Name: resolved.Name, Ref: ref.String(), Digest: resolved.Digest, WorkspaceID: scope}
	if ref.Kind == CapabilityKindCLI {
		capability.Platform = resolved.Platform
	}
	return capability, nil
}

// validResolution 检查解析结果：名称合法，摘要是 SHA-256，CLI 有平台。
func validResolution(ref automation.CapabilityRef, resolved ResolvedCapability) bool {
	digest, err := hex.DecodeString(resolved.Digest)
	if err != nil || len(digest) != 32 || resolved.Digest != strings.ToLower(resolved.Digest) || !capabilityName.MatchString(resolved.Name) {
		return false
	}
	if ref.Kind != CapabilityKindCLI {
		return true
	}
	return resolved.Platform == PlatformAny || platformName.MatchString(resolved.Platform)
}

// MigrateCapability 把带稳定资产 ID 的旧 MCP 引用转为 Marketplace 格式。
// 旧 Skill 引用只有名称，需要用户重新选择精确的共享资产。
func MigrateCapability(capability Capability) (Capability, bool) {
	if _, err := automation.ParseCapabilityRef(capability.Ref); err == nil {
		return capability, true
	}
	id, version, ok := strings.Cut(capability.Ref, "@")
	if !ok || id == "" {
		return capability, false
	}
	if capability.Kind != CapabilityKindMCP {
		return capability, false
	}
	converted := capability
	converted.Ref = automation.CapabilityMCP + "/" + id + "@" + version
	if _, err := automation.ParseCapabilityRef(converted.Ref); err != nil {
		return capability, false
	}
	return converted, true
}

// migrateCapabilities 转换一个环境的能力清单。changed 报告是否有能力被转换。
func migrateCapabilities(capabilities []Capability) (migrated []Capability, changed bool) {
	migrated = make([]Capability, 0, len(capabilities))
	for _, capability := range capabilities {
		converted, _ := MigrateCapability(capability)
		changed = changed || converted.Ref != capability.Ref
		migrated = append(migrated, converted)
	}
	return migrated, changed
}
