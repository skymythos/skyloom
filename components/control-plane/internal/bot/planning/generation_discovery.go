package flowplanner

import (
	"context"
	"encoding/json"

	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

// GenerationDiscovery is the bounded catalog context supplied to a generation
// call. Candidates remain raw tool summaries so the planner does not depend on
// a concrete planning-asset implementation package.
type GenerationDiscovery struct {
	WorkNodes GenerationDiscoveryCatalog `json:"worknodes"`
	Skills    GenerationDiscoveryCatalog `json:"skills"`
	MCP       GenerationDiscoveryCatalog `json:"mcp"`
}

// GenerationDiscoveryCatalog reports whether a one-hundred-item unfiltered
// search fully represented its visible catalog. At the search ceiling, further
// matching entries may exist and Complete must remain false.
type GenerationDiscoveryCatalog struct {
	Candidates       []json.RawMessage              `json:"candidates"`
	Excluded         []GenerationCandidateExclusion `json:"excludedExecutionCandidates,omitempty"`
	IncompleteReason string                         `json:"incompleteReason,omitempty"`
	Complete         bool                           `json:"complete"`
}

type GenerationCandidateExclusion struct {
	Reference PlanningAssetReference `json:"reference"`
	Reason    string                 `json:"reason"`
}

// discoverGenerationAssets discovers the three generation-time asset catalogs
// through the normal planning tool path. This deliberately preserves the
// session's authorization binding, exact-reference ledger, explicit budget,
// tool schema validation, and output-size enforcement.
func discoverGenerationAssets(ctx context.Context, request Request, session PlanningToolSession) (GenerationDiscovery, error) {
	worknodes := GenerationDiscoveryCatalog{Candidates: []json.RawMessage{}, Complete: false, IncompleteReason: "WorkNode screening skipped to preserve the remaining planning tool budget"}
	workNodeLimit := 100
	if request.Policy.ExecutionCapabilities != nil {
		if generation, ok := session.(*generationSession); ok {
			workNodeLimit = generation.planningBudgetSession.screeningLimit(100, 4)
		}
	}
	var err error
	if workNodeLimit > 0 {
		worknodes, err = discoverGenerationCatalog(ctx, request, session, PlanningToolWorkNodeSearch, workNodeLimit)
		if err != nil {
			return GenerationDiscovery{}, err
		}
		if request.Policy.ExecutionCapabilities != nil {
			worknodes, err = filterWorkNodeCandidates(ctx, request, session, worknodes)
			if err != nil {
				return GenerationDiscovery{}, err
			}
		}
	}
	skills := GenerationDiscoveryCatalog{Candidates: []json.RawMessage{}, Complete: true}
	if request.Policy.ExecutionCapabilities == nil || request.Policy.ExecutionCapabilities.Features.Skills == executionmanifest.CapabilitySupported {
		skills, err = discoverGenerationCatalog(ctx, request, session, PlanningToolSkillSearch, 100)
		if err != nil {
			return GenerationDiscovery{}, err
		}
	}
	mcp := GenerationDiscoveryCatalog{Candidates: []json.RawMessage{}, Complete: true}
	if request.Policy.ExecutionCapabilities == nil || request.Policy.ExecutionCapabilities.Features.MCP == executionmanifest.CapabilitySupported {
		mcp, err = discoverGenerationCatalog(ctx, request, session, PlanningToolMCPSearch, 100)
		if err != nil {
			return GenerationDiscovery{}, err
		}
	}
	return GenerationDiscovery{WorkNodes: worknodes, Skills: skills, MCP: mcp}, nil
}

func discoverGenerationCatalog(ctx context.Context, request Request, session PlanningToolSession, tool string, limit int) (GenerationDiscoveryCatalog, error) {
	raw, err := invokePlanningTool(ctx, request, session, tool, map[string]any{"query": "", "limit": limit})
	if err != nil {
		return GenerationDiscoveryCatalog{}, err
	}
	var candidates []json.RawMessage
	if json.Unmarshal(raw, &candidates) != nil || candidates == nil {
		return GenerationDiscoveryCatalog{}, stageFailure("invalid generation discovery result")
	}
	catalog := GenerationDiscoveryCatalog{Candidates: candidates, Complete: len(candidates) < limit}
	if !catalog.Complete {
		catalog.IncompleteReason = "catalog search reached its limit; more releases may exist"
	}
	return catalog, nil
}

// filterWorkNodeCandidates 读取精确模板合同后筛掉当前 Runner 无法执行的候选。
// 模板原 Model 会在任务中绑定到已选 Profile，显式 runtime 和功能要求则必须满足快照。
func filterWorkNodeCandidates(ctx context.Context, request Request, session PlanningToolSession, catalog GenerationDiscoveryCatalog) (GenerationDiscoveryCatalog, error) {
	compatible := make([]json.RawMessage, 0, len(catalog.Candidates))
	for _, raw := range catalog.Candidates {
		var candidate struct {
			Reference PlanningAssetReference `json:"reference"`
		}
		if json.Unmarshal(raw, &candidate) != nil || candidate.Reference.Kind != PlanningAssetWorkNode || !validPlanningAssetReference(candidate.Reference) {
			return GenerationDiscoveryCatalog{}, stageFailure("invalid WorkNode candidate reference")
		}
		ref := candidate.Reference
		detailRaw, err := invokePlanningTool(ctx, request, session, PlanningToolWorkNodeGet, map[string]string{"name": ref.Name, "version": ref.Version, "digest": ref.Digest})
		if err != nil {
			return GenerationDiscoveryCatalog{}, err
		}
		var detail struct {
			Reference PlanningAssetReference `json:"reference"`
			Content   json.RawMessage        `json:"content"`
		}
		if json.Unmarshal(detailRaw, &detail) != nil || detail.Reference != ref || len(detail.Content) == 0 {
			return GenerationDiscoveryCatalog{}, stageFailure("invalid exact WorkNode candidate content")
		}
		var node flowspec.WorkNode
		if json.Unmarshal(detail.Content, &node) != nil {
			catalog.Excluded = append(catalog.Excluded, GenerationCandidateExclusion{Reference: ref, Reason: "WorkNode content is invalid"})
			continue
		}
		node.ID, node.Model = ref.Name, request.Policy.ExecutionCapabilities.Profile.ID
		if err := bindAndValidateExecutionCapabilities(&node, request.Policy.ExecutionCapabilities); err != nil {
			catalog.Excluded = append(catalog.Excluded, GenerationCandidateExclusion{Reference: ref, Reason: err.Error()})
			continue
		}
		compatible = append(compatible, raw)
	}
	catalog.Candidates = compatible
	return catalog, nil
}
