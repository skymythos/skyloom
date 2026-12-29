package capabilityhttp

import (
	"context"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	environmentconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

type personalMCPConfiguration interface {
	ResolvePersonalForUse(context.Context, iam.Principal, environmentconfig.ResolveRequest) (environmentconfig.UseSnapshot, error)
}

type workspaceEnvironmentDirectory interface {
	ListEnvironments(context.Context, iam.Principal, string) ([]environmentconfig.Environment, error)
	SaveEnvironment(context.Context, iam.Principal, environmentconfig.SaveEnvironmentRequest) (environmentconfig.Environment, error)
}

func (h *Handler) resolvePersonalMCPConfiguration(ctx context.Context, p iam.Principal, r environmentconfig.ResolveRequest) (environmentconfig.UseSnapshot, error) {
	if personal, ok := h.config.MCPConfiguration.(personalMCPConfiguration); ok {
		return personal.ResolvePersonalForUse(ctx, p, r)
	}
	return h.config.MCPConfiguration.ResolveForUse(ctx, p, r)
}

func (h *Handler) resolveMCPDiscoveryConfiguration(ctx context.Context, p iam.Principal, credentialMode, employeeID string, r environmentconfig.ResolveRequest) (environmentconfig.UseSnapshot, error) {
	if credentialMode == "workspace" {
		if strings.TrimSpace(employeeID) != "" {
			ctx = artifactruntime.WithEmployeeID(ctx, employeeID)
		}
		if (r.EnvironmentID == "" || r.EnvironmentID == "default") && strings.TrimSpace(r.WorkspaceID) != "" {
			if resolvedID := h.resolveWorkspaceMCPEnvironmentID(ctx, p, r.WorkspaceID); resolvedID != "" {
				r.EnvironmentID = resolvedID
			}
		}
		return h.config.MCPConfiguration.ResolveForUse(ctx, p, r)
	}
	return h.resolvePersonalMCPConfiguration(ctx, p, r)
}

func (h *Handler) resolveWorkspaceMCPEnvironmentID(ctx context.Context, p iam.Principal, workspaceID string) string {
	dir, ok := h.config.MCPConfiguration.(workspaceEnvironmentDirectory)
	if !ok {
		return ""
	}
	ws := strings.TrimSpace(workspaceID)
	envs, err := dir.ListEnvironments(ctx, p, ws)
	if err == nil {
		for _, env := range envs {
			if env.WorkspaceID == ws && env.OwnerUserID == "" {
				return env.ID
			}
		}
	}
	if !p.CanWriteWorkspace(ws) && !p.CanOperatePlatform() {
		return ""
	}
	created, createErr := dir.SaveEnvironment(ctx, p, environmentconfig.SaveEnvironmentRequest{
		Environment: environmentconfig.Environment{
			WorkspaceID: ws,
			Name:        "默认托管环境",
			Description: "托管代理默认共享运行环境",
		},
	})
	if createErr != nil {
		return ""
	}
	return created.ID
}
