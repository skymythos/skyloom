package application

import (
	"context"
	"errors"
	"fmt"
	"strings"

	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library/mcpassetpolicy"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration/managedruntime"
	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	capabilityprovisioner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/capabilityprovisioner"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

const managedRoleWorkNodeID = "managed-role"

var errInvalidManagedRolePreparation = errors.New("invalid managed Role Agent capability preparation")

type managedRoleCapabilityProvisioner interface {
	Prepare(context.Context, identity.Principal, capabilityprovisioner.Request) (capabilityprovisioner.Result, error)
}

// managedRolePreparationRequest contains the frozen Agent release and a
// task-scoped execution ID. The latter is deliberately distinct from the
// Marketplace release ID: download and MCP egress tokens are task-scoped.
type managedRolePreparationRequest struct {
	TaskID        string
	WorkspaceID   string
	ReleaseID     string
	ReleaseDigest string
	Role          *assetlibrary.ManagedRoleSpec
}

// managedRoleCapabilityPreparer projects a managed Role release into the same
// single-WorkNode frozen snapshot consumed by the ordinary capability
// provisioner. Marketplace references are resolved separately by exact asset ID.
type managedRoleCapabilityPreparer struct {
	provisioner managedRoleCapabilityProvisioner
	assets      managedRoleAssetDependencies
}

// prepareManagedRoleCapabilities is the main wiring seam. InvocationID is
// deterministic for the Role Agent turn, so its derived task ID remains stable
// across Start recovery and keeps download/egress grants on one execution.
func prepareManagedRoleCapabilities(ctx context.Context, principal identity.Principal, provisioner managedRoleCapabilityProvisioner, input managedruntime.StartRequest, assets ...managedRoleAssetDependencies) (capabilityprovisioner.Result, error) {
	deps := managedRoleAssetDependencies{}
	if len(assets) > 0 {
		deps = assets[0]
	}
	return (managedRoleCapabilityPreparer{provisioner: provisioner, assets: deps}).Prepare(ctx, principal, managedRolePreparationRequest{
		TaskID:        "task-managed-role-" + strings.TrimSpace(input.InvocationID),
		WorkspaceID:   input.Workspace.WorkspaceID,
		ReleaseID:     input.Definition.ReleaseID,
		ReleaseDigest: input.Definition.ReleaseDigest,
		Role:          &assetlibrary.ManagedRoleSpec{AgentKind: assetlibrary.AgentExecutionManagedRole, SchemaVersion: "v1", Instructions: input.Definition.RolePrompt, CapabilityRefs: append([]assetlibrary.ManagedCapabilityReference(nil), input.Definition.Capabilities...), MCPToolPolicies: input.Definition.MCPToolPolicies},
	})
}

func (preparer managedRoleCapabilityPreparer) Prepare(ctx context.Context, principal identity.Principal, request managedRolePreparationRequest) (capabilityprovisioner.Result, error) {
	request.TaskID = strings.TrimSpace(request.TaskID)
	request.WorkspaceID = strings.TrimSpace(request.WorkspaceID)
	request.ReleaseID = strings.TrimSpace(request.ReleaseID)
	request.ReleaseDigest = strings.TrimSpace(request.ReleaseDigest)
	if preparer.provisioner == nil || principal.SubjectID == "" || !principal.CanAccessWorkspace(request.WorkspaceID) || request.TaskID == "" || request.WorkspaceID == "" || request.ReleaseID == "" || request.ReleaseDigest == "" || request.Role == nil {
		return capabilityprovisioner.Result{}, errInvalidManagedRolePreparation
	}

	assetRefs, legacyRole := splitManagedAssetReferences(request.Role)
	for _, ref := range legacyRole.CapabilityRefs {
		if ref.Kind != "mcp" {
			continue
		}
		if mcpassetpolicy.RestrictsTools(request.Role.MCPToolPolicies[mcpassetpolicy.BindingKey("", ref.Name, ref.Version)]) {
			return capabilityprovisioner.Result{}, fmt.Errorf("%w: legacy MCP %s does not support tool policy enforcement", errInvalidManagedRolePreparation, ref.Name)
		}
	}
	legacyRequest := request
	legacyRequest.Role = &legacyRole
	snapshot, err := managedRoleSnapshot(ctx, legacyRequest)
	if err != nil {
		return capabilityprovisioner.Result{}, err
	}
	result, err := preparer.provisioner.Prepare(ctx, principal, capabilityprovisioner.Request{
		TaskID: request.TaskID, WorkspaceID: request.WorkspaceID,
		FlowID: "managed-role", FlowVersion: "1.0.0", FrozenFlow: &snapshot,
	})
	if err != nil {
		return capabilityprovisioner.Result{}, err
	}
	if len(result.Lock.LocalMCP) != 0 {
		return capabilityprovisioner.Result{}, ErrManagedRoleLocalMCPUnsupported
	}
	if len(assetRefs) == 0 {
		return result, nil
	}
	if preparer.assets.catalog == nil {
		return capabilityprovisioner.Result{}, errInvalidManagedRolePreparation
	}
	return preparer.prepareAssets(ctx, principal, request, result, assetRefs)
}

func managedRoleSnapshot(ctx context.Context, request managedRolePreparationRequest) (flowplanner.Snapshot, error) {
	role := request.Role
	if role.AgentKind != assetlibrary.AgentExecutionManagedRole || role.SchemaVersion != "v1" || strings.TrimSpace(role.Instructions) == "" {
		return flowplanner.Snapshot{}, errInvalidManagedRolePreparation
	}
	skills, mcp, assets, err := managedRolePlanningAssets(role.CapabilityRefs)
	if err != nil {
		return flowplanner.Snapshot{}, err
	}
	proposal := flowplanner.Proposal{
		Source: flowplanner.Source{Kind: flowplanner.SourceGenerated}, Explanation: "Frozen managed Role Agent release", Confidence: 1, Risk: flowplanner.RiskLow,
		AuthorizedAssets: assets,
		WorkNodes:        []flowspec.WorkNode{{ID: managedRoleWorkNodeID, Title: "Managed Role", Kind: flowspec.WorkNodeGenerated, Prompt: strings.TrimSpace(role.Instructions), Model: "managed-role", Outputs: []string{"result"}, Skills: skills, MCP: mcp}},
	}
	planner, err := flowplanner.New(flowplanner.Config{Agent: flowplanner.AgentFunc(func(_ context.Context, _ flowplanner.AgentRequest) (flowplanner.Proposal, error) {
		return proposal, nil
	})})
	if err != nil {
		return flowplanner.Snapshot{}, errInvalidManagedRolePreparation
	}
	return planner.Plan(ctx, flowplanner.Request{TaskID: request.TaskID, WorkspaceID: request.WorkspaceID, Intent: "execute managed Role Agent", Revision: 1, Policy: flowplanner.CapabilityPolicy{Models: []string{"managed-role"}}})
}

func managedRolePlanningAssets(refs []assetlibrary.ManagedCapabilityReference) (skills, mcp []string, assets []flowplanner.PlanningAssetReference, err error) {
	skills, mcp = make([]string, 0), make([]string, 0)
	assets = make([]flowplanner.PlanningAssetReference, 0, len(refs))
	for _, ref := range refs {
		name, version, digest := strings.TrimSpace(ref.Name), strings.TrimSpace(ref.Version), strings.TrimPrefix(strings.TrimSpace(ref.Digest), "sha256:")
		if name == "" || version == "" || digest == "" {
			return nil, nil, nil, errInvalidManagedRolePreparation
		}
		asset := flowplanner.PlanningAssetReference{Name: name, Version: version, Digest: digest}
		switch ref.Kind {
		case "skill":
			asset.Kind, skills = flowplanner.PlanningAssetSkill, append(skills, name+"@"+version)
		case "mcp":
			asset.Kind, mcp = flowplanner.PlanningAssetMCP, append(mcp, name+"@"+version)
		default:
			return nil, nil, nil, errInvalidManagedRolePreparation
		}
		assets = append(assets, asset)
	}
	return skills, mcp, assets, nil
}
