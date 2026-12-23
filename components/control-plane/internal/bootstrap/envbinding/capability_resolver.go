package envbinding

import (
	"context"
	"errors"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// CapabilityCatalog 是 Marketplace 的能力解析。*assetlibrary.Service 满足它，并按别名解析旧注册表 Skill。
type CapabilityCatalog interface {
	ResolveCapability(context.Context, identity.Principal, string, automation.CapabilityRef) (assetlibrary.ResolvedCapability, error)
}

// EnvironmentCapabilityResolver 用 Marketplace 解析环境能力：名称取资产名称，摘要取发布摘要，CLI 带平台。
type EnvironmentCapabilityResolver struct {
	Assets CapabilityCatalog
}

func (r EnvironmentCapabilityResolver) ResolveCapability(ctx context.Context, p identity.Principal, workspaceID string, ref automation.CapabilityRef) (environmentconfig.ResolvedCapability, error) {
	if r.Assets == nil {
		return environmentconfig.ResolvedCapability{}, environmentconfig.ErrUnavailable
	}
	resolved, err := r.Assets.ResolveCapability(ctx, p, workspaceID, ref)
	if err != nil {
		return environmentconfig.ResolvedCapability{}, catalogError(err)
	}
	return environmentconfig.ResolvedCapability{Ref: resolved.Ref, Name: resolved.Name, Digest: resolved.Digest, Platform: resolved.Platform}, nil
}

// catalogError 把 Marketplace 的错误映射为环境配置的错误。
func catalogError(err error) error {
	switch {
	case errors.Is(err, assetlibrary.ErrForbidden):
		return environmentconfig.ErrForbidden
	case errors.Is(err, assetlibrary.ErrNotFound):
		return environmentconfig.ErrCapabilityNotFound
	case errors.Is(err, assetlibrary.ErrInvalid):
		return environmentconfig.ErrInvalid
	}
	return err
}
