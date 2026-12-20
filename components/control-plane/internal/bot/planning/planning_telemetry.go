package flowplanner

import (
	"context"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
)

// PlanningModelCall is the bounded, secret-free observation emitted for every
// planner model loop, including calls that return an error with partial usage.
type PlanningModelCall struct {
	WorkspaceID               string
	TaskID                    string
	Phase                     string
	ModelID                   string
	StartedAt                 time.Time
	EndedAt                   time.Time
	Kind                      agentruntime.RuntimeCallKind
	ToolName                  string
	Usage                     agentruntime.Usage
	CallID                    string
	PhaseState                agentruntime.RuntimeCallPhase
	Pricing                   llmcost.Snapshot
	Content                   *agentruntime.RuntimeCallContent
	ReasoningIncludedInOutput bool
	Err                       error
}

type PlanningModelCallObserver func(context.Context, PlanningModelCall) error
