package cowork

import (
	"context"
	"errors"
	"math"
	"slices"

	agents "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

type PublishedAgents struct {
	Service *autopilot.Service
}

func (a PublishedAgents) Resolve(ctx context.Context, p iam.Principal, workspace, agentID string, version uint64, newBinding bool) (agents.PublishedAgentSpec, error) {
	if version == 0 || version > math.MaxInt {
		return agents.PublishedAgentSpec{}, agents.ErrInvalid
	}
	if a.Service == nil {
		return agents.PublishedAgentSpec{}, agents.ErrUnavailable
	}
	spec, err := a.Service.ResolvePublishedAgentVersionForUse(ctx, p, workspace, agentID, int(version), newBinding)
	if err != nil {
		return agents.PublishedAgentSpec{}, publishedAgentError(err)
	}
	capabilities := slices.Clone(spec.Capabilities)
	var mcpToolPolicies map[string]map[string]string
	for _, locked := range spec.MCPBindings {
		capabilities = append(capabilities, automation.Capability{
			Kind:   automation.CapabilityMCP,
			Ref:    locked.Binding.MCPID,
			SHA256: locked.Digest,
		})
		if len(locked.Binding.ToolPolicies) == 0 {
			continue
		}
		if mcpToolPolicies == nil {
			mcpToolPolicies = make(map[string]map[string]string, len(spec.MCPBindings))
		}
		policies := make(map[string]string, len(locked.Binding.ToolPolicies))
		for tool, policy := range locked.Binding.ToolPolicies {
			policies[tool] = string(policy)
		}
		mcpToolPolicies[locked.Binding.MCPID] = policies
	}
	return agents.PublishedAgentSpec{
		ExecutionDigest: spec.ExecutionDigest, RolePrompt: spec.Instructions, Model: spec.ModelRef,
		RuntimeID: spec.Runtime, Protocol: spec.Protocol, EnvironmentID: spec.EnvironmentID,
		Capabilities: capabilities, MCPToolPolicies: mcpToolPolicies,
		RequireEnvironment: spec.EnvironmentID != "" || len(capabilities) > 0, ImageDigest: spec.ImageDigest, ImageTemplateID: spec.ImageTemplateID,
	}, nil
}

func publishedAgentError(err error) error {
	switch {
	case errors.Is(err, autopilot.ErrInvalid):
		return agents.ErrInvalid
	case errors.Is(err, autopilot.ErrForbidden):
		return agents.ErrForbidden
	case errors.Is(err, autopilot.ErrNotFound):
		return agents.ErrNotFound
	case errors.Is(err, autopilot.ErrConflict), errors.Is(err, autopilot.ErrReleaseUnavailable), errors.Is(err, autopilot.ErrUnpublished):
		return agents.ErrConflict
	default:
		return errors.Join(agents.ErrUnavailable, err)
	}
}
