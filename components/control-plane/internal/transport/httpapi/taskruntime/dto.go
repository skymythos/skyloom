package taskruntime

import (
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
)

type cancelTurnResponse struct {
	Turn  workspaceagent.Turn   `json:"turn"`
	Event *workspaceagent.Event `json:"event"`
}

type workspaceHeatmapReport struct {
	From           time.Time                 `json:"from"`
	To             time.Time                 `json:"to"`
	Timezone       string                    `json:"timezone"`
	Bucket         string                    `json:"bucket"`
	Buckets        []observabilityrun.Bucket `json:"buckets"`
	Summary        observabilityrun.Summary  `json:"summary"`
	IndexEvidence  string                    `json:"indexEvidence"`
	DetailEvidence string                    `json:"detailEvidence"`
}

type workspaceModelCostReport struct {
	From           time.Time                    `json:"from"`
	To             time.Time                    `json:"to"`
	Models         []observabilityrun.ModelCost `json:"models"`
	Summary        observabilityrun.Summary     `json:"summary"`
	IndexEvidence  string                       `json:"indexEvidence"`
	DetailEvidence string                       `json:"detailEvidence"`
}

type acceptedCommandResponse struct {
	Accepted  bool   `json:"accepted"`
	CommandID string `json:"commandId"`
}
