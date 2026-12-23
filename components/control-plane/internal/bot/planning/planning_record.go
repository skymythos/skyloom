package flowplanner

import "slices"

// TaskAnalysis is the task-scoped understanding produced before asset search.
// It records the basis for the later Flow decision without becoming a reusable
// asset itself.
type TaskAnalysis struct {
	Objective          string   `json:"objective"`
	Constraints        []string `json:"constraints"`
	Deliverables       []string `json:"deliverables"`
	AcceptanceCriteria []string `json:"acceptanceCriteria"`
	SearchQuery        string   `json:"searchQuery"`
}

// FlowAssessment records whether one exact published asset suits the task.
type FlowAssessment struct {
	Reference PlanningAssetReference `json:"reference"`
	Suitable  bool                   `json:"suitable"`
	Reason    string                 `json:"reason"`
}

// FlowDecision selects a published Flow for reuse or records why the task
// needs a generated Flow. Mode is deliberately represented as a string so the
// runtime owns validation of its tool-backed decision.
type FlowDecision struct {
	Mode        string                  `json:"mode"`
	Selected    *PlanningAssetReference `json:"selected"`
	Assessments []FlowAssessment        `json:"assessments"`
	Reason      string                  `json:"reason"`
	Confidence  float64                 `json:"confidence"`
	Risk        RiskLevel               `json:"risk"`
}

// PlanningRecord preserves the analysis and reuse-or-generate decision that
// led to a frozen task Snapshot.
type PlanningRecord struct {
	Analysis TaskAnalysis `json:"analysis"`
	Decision FlowDecision `json:"decision"`
}

// ClonePlanningRecord returns an ownership-isolated copy suitable for a
// proposal, Snapshot, or Registry boundary. A nil record remains nil so
// snapshots created before this contract keep their canonical JSON unchanged.
func ClonePlanningRecord(record *PlanningRecord) *PlanningRecord {
	if record == nil {
		return nil
	}
	clone := *record
	clone.Analysis.Constraints = slices.Clone(record.Analysis.Constraints)
	clone.Analysis.Deliverables = slices.Clone(record.Analysis.Deliverables)
	clone.Analysis.AcceptanceCriteria = slices.Clone(record.Analysis.AcceptanceCriteria)
	clone.Decision.Assessments = slices.Clone(record.Decision.Assessments)
	if record.Decision.Selected != nil {
		selected := *record.Decision.Selected
		clone.Decision.Selected = &selected
	}
	return &clone
}
