package capabilityhttp

import (
	"context"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	environmentconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
)

type personalMCPConfiguration interface {
	ResolvePersonalForUse(context.Context, iam.Principal, environmentconfig.ResolveRequest) (environmentconfig.UseSnapshot, error)
}

func (h *Handler) resolvePersonalMCPConfiguration(ctx context.Context, p iam.Principal, r environmentconfig.ResolveRequest) (environmentconfig.UseSnapshot, error) {
	if personal, ok := h.config.MCPConfiguration.(personalMCPConfiguration); ok {
		return personal.ResolvePersonalForUse(ctx, p, r)
	}
	return h.config.MCPConfiguration.ResolveForUse(ctx, p, r)
}
