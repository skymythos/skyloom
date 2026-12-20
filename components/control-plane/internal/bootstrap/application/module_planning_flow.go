package application

import (
	"context"
	"encoding/hex"
	"fmt"
	appenv "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/envbinding"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/integrations"
	"strings"
	"time"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	planningstore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/store"
	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	environmentconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/google/uuid"
)

type publishedFlowReader interface {
	GetPublished(context.Context, string, string) (flowregistry.Definition, error)
}

type flowReleaseResolver interface {
	GetFlowRelease(context.Context, string, flowplanner.ReleaseReference) (flowplanner.FlowRelease, error)
}

type explicitCapabilityResolver interface {
	Resolve(context.Context, identity.Principal, capabilityregistry.ResolveRequest) (capabilityregistry.ResolveResult, error)
}

type publishedMCPCapabilityResolver interface {
	ResolveCapability(context.Context, identity.Principal, string, automation.CapabilityRef) (assetlibrary.ResolvedCapability, error)
}

// taskFlowPlanner 在任务创建时冻结 Flow 规划快照。
// 智能 Flow 由中央 Planner 生成；用户选择的 Flow 版本直接冻结为 Release 提案。
type taskFlowPlanner struct {
	employees    *employeeWorkNodeResolver
	generated    planningstore.GeneratedStore
	planner      *flowplanner.Service
	store        flowplanner.PlanningStore
	flows        publishedFlowReader
	catalog      flowReleaseResolver
	capabilities explicitCapabilityResolver
	marketplace  publishedMCPCapabilityResolver
	artifacts    environmentconfig.Authorizer
}

func (p taskFlowPlanner) plan(ctx context.Context, request remotetask.CreateRequest, taskID string) (flowplanner.Snapshot, error) {
	if err := request.ExecutionCapabilities.ValidateForPlanning(time.Now()); err != nil {
		return flowplanner.Snapshot{}, fmt.Errorf("resolve planning execution capabilities: %w", err)
	}
	if existing, found, getErr := existingTaskFlowSnapshot(ctx, p.generated, request.WorkspaceID, taskID, 1); getErr != nil {
		return flowplanner.Snapshot{}, getErr
	} else if found {
		return existing, nil
	}
	intentParts := taskFlowIntentParts(request)
	activePlanner, modelProfile, plannerErr := workflowPlannerForRequest(p.planner, request)
	if plannerErr != nil {
		return flowplanner.Snapshot{}, plannerErr
	}
	selectedSkills, selectedMCP, intentParts, err := p.configuredSelection(ctx, request, intentParts)
	if err != nil {
		return flowplanner.Snapshot{}, err
	}
	if request.FlowID != "intelligent" {
		if activePlanner, selectedSkills, selectedMCP, err = p.releasePlanner(ctx, request, modelProfile, selectedSkills, selectedMCP); err != nil {
			return flowplanner.Snapshot{}, err
		}
	}
	ctx = integrations.WithTaskPlanningModel(ctx, request.ModelRef)
	snapshot, planErr := activePlanner.Plan(ctx, flowplanner.Request{TaskID: taskID, WorkspaceID: request.WorkspaceID, Intent: strings.Join(intentParts, "\n"), Revision: 1, Policy: flowplanner.CapabilityPolicy{Models: []string{modelProfile}, Skills: uniqueStrings(selectedSkills), MCP: uniqueStrings(selectedMCP), ExecutionCapabilities: request.ExecutionCapabilities.Clone()}})
	if planErr != nil {
		return flowplanner.Snapshot{}, planErr
	}
	if p.store != nil {
		return snapshot, nil
	}
	_, saveErr := p.generated.SaveGenerated(ctx, snapshot)
	return snapshot, saveErr
}

// taskFlowIntentParts 把任务标题、文档和工作项组成规划意图。
func taskFlowIntentParts(request remotetask.CreateRequest) []string {
	intentParts := []string{request.Title}
	for _, document := range request.Documents {
		intentParts = append(intentParts, document.Title, document.Content)
	}
	for _, item := range request.WorkItems {
		intentParts = append(intentParts, item.Title)
	}
	return intentParts
}

// taskCreatorPrincipal 返回任务创建者本人的身份，且该身份可以访问任务所在 Workspace。
func taskCreatorPrincipal(ctx context.Context, request remotetask.CreateRequest) (identity.Principal, bool) {
	principal, exists := identity.PrincipalFromContext(ctx)
	if !exists || principal.SubjectID != request.CreatedByUserID || !principal.CanAccessWorkspace(request.WorkspaceID) {
		return identity.Principal{}, false
	}
	return principal, true
}

// configuredSelection 读取智能 Flow 上用户明确选择的运行时制品配置，并把它们写进规划意图。
func (p taskFlowPlanner) configuredSelection(ctx context.Context, request remotetask.CreateRequest, intentParts []string) ([]string, []string, []string, error) {
	if request.FlowID != "intelligent" || request.ArtifactConfiguration == nil {
		return nil, nil, intentParts, nil
	}
	principal, ok := taskCreatorPrincipal(ctx, request)
	if !ok {
		return nil, nil, nil, capabilityregistry.ErrForbidden
	}
	selectedSkills, selectedMCP, selectionErr := appenv.ConfiguredPlanningReferences(ctx, principal, request.WorkspaceID, request.ArtifactConfiguration, p.artifacts)
	if selectionErr != nil {
		return nil, nil, nil, selectionErr
	}
	intentParts = append(intentParts, "The user explicitly selected runtime artifact configurations. The generated Flow must use these exact capabilities: Skills="+strings.Join(selectedSkills, ",")+"; MCP="+strings.Join(selectedMCP, ",")+". Preserve their exact versions; do not omit them.")
	return selectedSkills, selectedMCP, intentParts, nil
}

// releasePlanner 为用户选择的不可变 Flow 版本创建只返回该版本提案的 Planner。
func (p taskFlowPlanner) releasePlanner(ctx context.Context, request remotetask.CreateRequest, modelProfile string, selectedSkills, selectedMCP []string) (*flowplanner.Service, []string, []string, error) {
	principal, ok := taskCreatorPrincipal(ctx, request)
	if !ok {
		return nil, nil, nil, capabilityregistry.ErrForbidden
	}
	selected, resolvedRelease, err := p.publishedRelease(ctx, request)
	if err != nil {
		return nil, nil, nil, err
	}
	resolvedRelease.WorkNodes, err = p.employees.freeze(ctx, principal, request, resolvedRelease.WorkNodes)
	if err != nil {
		return nil, nil, nil, err
	}
	normalizeTaskModelReferences(resolvedRelease.WorkNodes, request, modelProfile)
	selection := explicitFlowWorkNodes(request.FlowID, selected, resolvedRelease.WorkNodes, modelProfile)
	if len(selection.references) > 0 {
		locked, lockErr := p.lockedCapabilityAssets(ctx, principal, request.WorkspaceID, selection.references)
		if lockErr != nil {
			return nil, nil, nil, lockErr
		}
		selection.assets = append(selection.assets, locked...)
	}
	proposal := flowplanner.Proposal{Source: flowplanner.Source{Kind: flowplanner.SourceRelease, FlowID: request.FlowID, Version: selected.Version, Digest: selected.Digest}, Explanation: "The user selected an immutable Workspace Flow release.", Confidence: 1, Risk: flowplanner.RiskLow, WorkNodes: selection.worknodes, AuthorizedAssets: uniquePlanningAssetReferences(selection.assets)}
	activePlanner, err := flowplanner.New(flowplanner.Config{Agent: flowplanner.AgentFunc(func(context.Context, flowplanner.AgentRequest) (flowplanner.Proposal, error) { return proposal, nil }), PlanningStore: p.store})
	if err != nil {
		return nil, nil, nil, err
	}
	return activePlanner, append(selectedSkills, selection.skills...), append(selectedMCP, selection.mcp...), nil
}

// publishedRelease 找到请求选择的已发布 Flow 版本，并通过目录解析它的 WorkNode。
func (p taskFlowPlanner) publishedRelease(ctx context.Context, request remotetask.CreateRequest) (flowregistry.Release, flowplanner.FlowRelease, error) {
	definition, err := p.flows.GetPublished(ctx, request.WorkspaceID, request.FlowID)
	if err != nil {
		return flowregistry.Release{}, flowplanner.FlowRelease{}, err
	}
	for index := range definition.Releases {
		if definition.Releases[index].Version != request.FlowVersion {
			continue
		}
		selected := definition.Releases[index]
		resolvedRelease, resolveErr := p.catalog.GetFlowRelease(ctx, request.WorkspaceID, flowplanner.ReleaseReference{Name: request.FlowID, Version: selected.Version, Digest: selected.Digest})
		if resolveErr != nil {
			return flowregistry.Release{}, flowplanner.FlowRelease{}, resolveErr
		}
		return selected, resolvedRelease, nil
	}
	return flowregistry.Release{}, flowplanner.FlowRelease{}, flowregistry.ErrNotFound
}

// explicitFlowSelection 是用户选择的 Flow 版本冻结后的 WorkNode、授权资产和能力引用。
type explicitFlowSelection struct {
	worknodes  []flowspec.WorkNode
	assets     []flowplanner.PlanningAssetReference
	references []capabilityregistry.CapabilityReference
	skills     []string
	mcp        []string
}

func explicitFlowWorkNodes(flowID string, release flowregistry.Release, worknodes []flowspec.WorkNode, modelProfile string) explicitFlowSelection {
	selection := explicitFlowSelection{
		worknodes:  append([]flowspec.WorkNode(nil), worknodes...),
		assets:     []flowplanner.PlanningAssetReference{{Kind: flowplanner.PlanningAssetFlow, Name: flowID, Version: release.Version, Digest: release.Digest}},
		references: make([]capabilityregistry.CapabilityReference, 0),
	}
	for index := range selection.worknodes {
		worknode := &selection.worknodes[index]
		if worknode.Model == "" || worknode.Model == "task-default" {
			worknode.Model = modelProfile
		}
		if worknode.Template != nil {
			selection.assets = append(selection.assets, flowplanner.PlanningAssetReference{Kind: flowplanner.PlanningAssetWorkNode, Name: worknode.Template.Name, Version: worknode.Template.Version, Digest: worknode.Template.Digest})
		}
		selection.skills = append(selection.skills, worknode.Skills...)
		selection.mcp = append(selection.mcp, worknode.MCP...)
		for _, value := range worknode.Skills {
			selection.references = append(selection.references, explicitCapabilityReference(capabilityregistry.KindSkill, value))
		}
		for _, value := range worknode.MCP {
			selection.references = append(selection.references, explicitCapabilityReference(capabilityregistry.KindMCP, value))
		}
	}
	return selection
}

// explicitCapabilityReference 把 name@version 转换为必需的能力引用；没有版本时使用 latest。
func explicitCapabilityReference(kind capabilityregistry.Kind, value string) capabilityregistry.CapabilityReference {
	name, version, found := strings.Cut(strings.TrimSpace(value), "@")
	if !found {
		version = "latest"
	}
	return capabilityregistry.CapabilityReference{Kind: kind, Name: name, Version: version, Required: true}
}

// lockedCapabilityAssets 解析 Flow 版本引用的能力，返回带摘要的授权资产。
func (p taskFlowPlanner) lockedCapabilityAssets(ctx context.Context, principal identity.Principal, workspaceID string, references []capabilityregistry.CapabilityReference) ([]flowplanner.PlanningAssetReference, error) {
	legacy := make([]capabilityregistry.CapabilityReference, 0, len(references))
	assets := make([]flowplanner.PlanningAssetReference, 0, len(references))
	for _, reference := range references {
		if reference.Kind != capabilityregistry.KindMCP || !isPublishedMCPID(reference.Name) {
			legacy = append(legacy, reference)
			continue
		}
		asset, err := p.lockPublishedMCPAsset(ctx, principal, workspaceID, reference)
		if err != nil {
			return nil, err
		}
		assets = append(assets, asset)
	}
	if len(legacy) == 0 {
		return assets, nil
	}
	if p.capabilities == nil {
		return nil, capabilityregistry.ErrInvalid
	}
	resolvedCapabilities, err := p.capabilities.Resolve(ctx, principal, capabilityregistry.ResolveRequest{WorkspaceID: workspaceID, References: legacy})
	if err != nil {
		return nil, fmt.Errorf("resolve explicit Flow capabilities: %w", err)
	}
	for _, lock := range resolvedCapabilities.Locks {
		kind := flowplanner.PlanningAssetSkill
		if lock.Kind == capabilityregistry.KindMCP {
			kind = flowplanner.PlanningAssetMCP
		}
		assets = append(assets, flowplanner.PlanningAssetReference{Kind: kind, Name: lock.Name, Version: lock.Version, Digest: lock.SHA256})
	}
	return assets, nil
}

func (p taskFlowPlanner) lockPublishedMCPAsset(ctx context.Context, principal identity.Principal, workspaceID string, reference capabilityregistry.CapabilityReference) (flowplanner.PlanningAssetReference, error) {
	if p.marketplace == nil || reference.Version == "latest" {
		return flowplanner.PlanningAssetReference{}, assetlibrary.ErrInvalid
	}
	ref := automation.CapabilityRef{Kind: automation.CapabilityMCP, AssetID: reference.Name, Version: reference.Version}
	resolved, err := p.marketplace.ResolveCapability(ctx, principal, workspaceID, ref)
	if err != nil {
		return flowplanner.PlanningAssetReference{}, fmt.Errorf("resolve published Flow MCP: %w", err)
	}
	if resolved.Ref != ref || resolved.MCP == nil || !validPublishedMCPDigest(resolved.Digest) {
		return flowplanner.PlanningAssetReference{}, assetlibrary.ErrInvalid
	}
	return flowplanner.PlanningAssetReference{Kind: flowplanner.PlanningAssetMCP, Name: ref.AssetID, Version: ref.Version, Digest: resolved.Digest}, nil
}

func isPublishedMCPID(value string) bool {
	id, err := uuid.Parse(value)
	return err == nil && id.String() == value
}

func validPublishedMCPDigest(value string) bool {
	if len(value) != 64 || strings.ToLower(value) != value {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}
