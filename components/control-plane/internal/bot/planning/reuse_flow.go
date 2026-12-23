package flowplanner

import (
	"context"
	"encoding/json"

	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

func reuseMatchedFlow(ctx context.Context, request Request, matching *flowMatchSession, session PlanningToolSession, decision FlowDecision) (Proposal, error) {
	if decision.Selected == nil {
		return Proposal{}, stageFailure("missing selected Flow")
	}
	content, ok := matching.SelectedFlow(*decision.Selected)
	if !ok {
		return Proposal{}, stageFailure("missing selected Flow content")
	}
	var flow struct {
		WorkspaceID string                       `json:"workspaceId,omitempty"`
		Title       string                       `json:"title"`
		Description string                       `json:"description,omitempty"`
		WorkNodes   []flowspec.WorkNode          `json:"worknodes"`
		Policy      executionmanifest.FlowPolicy `json:"policy,omitempty"`
		Assets      []PlanningAssetReference     `json:"assets,omitempty"`
	}
	if decodeStrict(content, &flow) != nil || len(flow.WorkNodes) == 0 {
		return Proposal{}, stageFailure("invalid selected Flow content")
	}
	models := normalizeStrings(request.Policy.Models)
	if len(models) == 0 {
		return Proposal{}, stageFailure("missing execution model")
	}
	fetched := map[string]bool{}
	get := func(ref PlanningAssetReference) error {
		key := planningAssetKey(ref)
		if fetched[key] {
			return nil
		}
		raw, err := invokePlanningTool(ctx, request, session, string(ref.Kind)+"_get", map[string]string{"name": ref.Name, "version": ref.Version, "digest": ref.Digest})
		if err != nil {
			return err
		}
		var detail struct {
			Reference PlanningAssetReference `json:"reference"`
		}
		if json.Unmarshal(raw, &detail) != nil || detail.Reference != ref {
			return stageFailure("referenced asset identity")
		}
		fetched[key] = true
		return nil
	}
	indexed := map[string][]PlanningAssetReference{}
	for _, ref := range flow.Assets {
		if !validPlanningAssetReference(ref) {
			return Proposal{}, stageFailure("invalid Flow dependency reference")
		}
		if ref.Kind == PlanningAssetSkill || ref.Kind == PlanningAssetMCP {
			indexed[string(ref.Kind)+"/"+ref.Name] = append(indexed[string(ref.Kind)+"/"+ref.Name], ref)
		}
	}

	for index := range flow.WorkNodes {
		node := &flow.WorkNodes[index]
		if len(models) == 1 {
			node.Model = models[0]
		} else {
			found := false
			for _, model := range models {
				found = found || model == node.Model
			}
			if !found {
				return Proposal{}, stageFailure("selected Flow model outside policy")
			}
		}
		if node.Template == nil || node.AgentRuntime.Name != "" {
			if err := bindAndValidateExecutionCapabilities(node, request.Policy.ExecutionCapabilities); err != nil {
				return Proposal{}, stageFailure("selected Flow requires unavailable execution capability: " + err.Error())
			}
		}
		if node.Template != nil {
			if err := get(PlanningAssetReference{Kind: PlanningAssetWorkNode, Name: node.Template.Name, Version: node.Template.Version, Digest: node.Template.Digest}); err != nil {
				return Proposal{}, err
			}
		}
		for _, group := range []struct {
			kind   PlanningAssetKind
			values []string
		}{{PlanningAssetSkill, node.Skills}, {PlanningAssetMCP, node.MCP}} {
			for _, value := range group.values {
				ref, err := exactCapabilityForValue(group.kind, value, indexed)
				if err != nil {
					return Proposal{}, stageFailure("missing exact Flow capability")
				}
				if err := get(ref); err != nil {
					return Proposal{}, err
				}
			}
		}
	}

	selected := decision.Selected
	return Proposal{Source: Source{WorkspaceID: flow.WorkspaceID, Kind: SourceRelease, FlowID: selected.Name, Version: selected.Version, Digest: selected.Digest}, Explanation: decision.Reason, Confidence: decision.Confidence, Risk: decision.Risk, WorkNodes: flow.WorkNodes, Policy: flow.Policy}, nil
}
