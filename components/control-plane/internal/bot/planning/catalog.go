package flowplanner

import (
	"context"

	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

// ReleaseReference identifies immutable catalog content. Search results are
// only discovery hints; callers must use this full reference for an exact read
// before a proposal can be frozen.
type ReleaseReference struct {
	WorkspaceID string `json:"workspaceId,omitempty"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Digest      string `json:"digest"`
}

type CatalogSearchRequest struct {
	WorkspaceID string
	Query       string
	Limit       int
	Policy      CapabilityPolicy
}

type FlowCandidate struct {
	Reference   ReleaseReference
	Title       string
	Description string
	Score       float64
	Reasons     []string
}

type FlowRelease struct {
	FlowCandidate
	WorkNodes []flowspec.WorkNode
	Policy    executionmanifest.FlowPolicy
}

// WorkNodeCandidate is the minimum immutable WorkNode release projection the
// platform Planner may inspect. It intentionally excludes Drafts and secrets.
type WorkNodeCandidate struct {
	Reference     ReleaseReference
	Title         string
	Prompt        string
	Model         string
	Skills          []string
	MCP             []string
	MCPAllowedTools map[string][]string
	AgentRuntime    executionmanifest.AgentRuntime
	Hooks         []executionmanifest.RuntimeHook
	Subagents     []executionmanifest.Subagent
	AttemptBudget executionmanifest.AttemptBudget
	Interaction   executionmanifest.Interaction
	Environment   []executionmanifest.EnvironmentVariable
	Caches        []executionmanifest.VersionReference
	Score         float64
	Reasons       []string
}

// Catalog is the Planner's read-only resource boundary. The Planner can find
// and exactly read published releases, but cannot create or mutate Registry
// resources through this interface.
type Catalog interface {
	SearchFlowReleases(context.Context, CatalogSearchRequest) ([]FlowCandidate, error)
	GetFlowRelease(context.Context, string, ReleaseReference) (FlowRelease, error)
	ListWorkNodeReleases(context.Context, string) ([]WorkNodeCandidate, error)
	SearchWorkNodeReleases(context.Context, CatalogSearchRequest) ([]WorkNodeCandidate, error)
	GetWorkNodeRelease(context.Context, string, ReleaseReference) (WorkNodeCandidate, error)
}
