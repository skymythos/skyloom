package dagrun

import (
	"errors"
	"fmt"
	"time"
)

type RecoveryTransition struct {
	ID               string    `json:"id"`
	Kind             string    `json:"kind"`
	SourceWorkNodeID string    `json:"sourceWorkNodeId"`
	SourceAttempt    int       `json:"sourceAttempt"`
	TargetWorkNodeID string    `json:"targetWorkNodeId"`
	FromGeneration   int       `json:"fromGeneration"`
	ToGeneration     int       `json:"toGeneration"`
	Reason           string    `json:"reason,omitempty"`
	EvidenceSHA256   string    `json:"evidenceSha256,omitempty"`
	CreatedAt        time.Time `json:"createdAt"`
}

type transitionRequest struct {
	ID               string
	Kind             string
	SourceWorkNodeID string
	SourceAttempt    int
	TargetWorkNodeID string
	Reason           string
	EvidenceSHA256   string
	Git              GitSelection
	Directive        *ResumeDirective
	Interrupted      []string
}

func applyTransition(flow Flow, previous Snapshot, request transitionRequest) (Snapshot, bool, error) {
	previous = previous.Clone()
	for _, record := range previous.RecoveryJournal {
		if record.ID == request.ID {
			return previous, false, nil
		}
	}
	flowStages := make(map[string]Stage, len(flow.WorkNodes))
	dependents := make(map[string][]string, len(flow.WorkNodes))
	for _, stage := range flow.WorkNodes {
		flowStages[stage.ID] = stage
		for _, dependency := range stage.DependsOn {
			dependents[dependency] = append(dependents[dependency], stage.ID)
		}
	}
	target := findStage(previous.WorkNodes, request.TargetWorkNodeID)
	if target == nil || flowStages[request.TargetWorkNodeID].ID == "" {
		return previous, false, fmt.Errorf("stage %q does not exist", request.TargetWorkNodeID)
	}
	if request.Kind == "semantic_rework" && !stageConsumesOutputFrom(flow.WorkNodes, request.SourceWorkNodeID, request.TargetWorkNodeID) {
		return previous, false, fmt.Errorf("gate stage %q cannot rework stage %q because it does not consume its output", request.SourceWorkNodeID, request.TargetWorkNodeID)
	}
	if request.Kind != "manual_resume" {
		total := 0
		perTarget := 0
		for _, record := range previous.RecoveryJournal {
			if record.Kind == "semantic_rework" || record.Kind == "approval_request_changes" {
				total++
				if record.TargetWorkNodeID == request.TargetWorkNodeID {
					perTarget++
				}
			}
		}
		if flow.Recovery.MaxTotalReworks > 0 && total >= flow.Recovery.MaxTotalReworks {
			return previous, false, errors.New("maximum total reworks exceeded")
		}
		if flow.Recovery.MaxReworksPerTarget > 0 && perTarget >= flow.Recovery.MaxReworksPerTarget {
			return previous, false, fmt.Errorf("maximum reworks for stage %q exceeded", request.TargetWorkNodeID)
		}
	}

	invalidated := map[string]struct{}{request.TargetWorkNodeID: {}}
	queue := []string{request.TargetWorkNodeID}
	for _, workNodeID := range request.Interrupted {
		if _, ok := flowStages[workNodeID]; !ok {
			return previous, false, fmt.Errorf("interrupted stage %q does not exist", workNodeID)
		}
		invalidated[workNodeID] = struct{}{}
		queue = append(queue, workNodeID)
	}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		for _, dependent := range dependents[current] {
			if _, exists := invalidated[dependent]; exists {
				continue
			}
			invalidated[dependent] = struct{}{}
			queue = append(queue, dependent)
		}
	}
	if request.Kind != "manual_resume" && flow.Recovery.MaxAttemptsPerStage > 0 {
		for _, stage := range previous.WorkNodes {
			if _, affected := invalidated[stage.ID]; affected && stage.Status != StagePending && normalizedAttempt(stage.Attempt)+1 > flow.Recovery.MaxAttemptsPerStage {
				return previous, false, fmt.Errorf("maximum attempts for stage %q exceeded", stage.ID)
			}
		}
	}

	fromGeneration := executionGeneration(previous)
	toGeneration := fromGeneration + 1
	for index := range previous.WorkNodes {
		stage := &previous.WorkNodes[index]
		if _, affected := invalidated[stage.ID]; !affected {
			continue
		}
		if stage.Status != StagePending {
			nextAttempt := normalizedAttempt(stage.Attempt) + 1
			stage.Attempts = append(stage.Attempts, stageAttemptEvidence(*stage, true))
			stage.Attempt = nextAttempt
		}
		stage.Generation = toGeneration
		stage.Status = StagePending
		stage.Git = request.Git
		stage.Directive = nil
		if stage.ID == request.TargetWorkNodeID && request.Directive != nil {
			directive := request.Directive.Clone()
			stage.Directive = &directive
		}
		stage.Artifacts = nil
		stage.Result = ""
		stage.Failure = ""
		stage.CodeRevision = ""
	}
	previous.ExecutionGeneration = toGeneration
	previous.Status = TaskRunning
	previous.MergeRequest = nil
	previous.Git = request.Git
	previous.RecoveryJournal = append(previous.RecoveryJournal, RecoveryTransition{
		ID: request.ID, Kind: request.Kind, SourceWorkNodeID: request.SourceWorkNodeID,
		SourceAttempt: request.SourceAttempt, TargetWorkNodeID: request.TargetWorkNodeID,
		FromGeneration: fromGeneration, ToGeneration: toGeneration, Reason: request.Reason,
		EvidenceSHA256: request.EvidenceSHA256, CreatedAt: time.Now().UTC(),
	})
	return previous, true, nil
}

func stageConsumesOutputFrom(worknodes []Stage, sourceWorkNodeID, targetWorkNodeID string) bool {
	outputs := make(map[string]struct{})
	var source *Stage
	for index := range worknodes {
		stage := &worknodes[index]
		if stage.ID == targetWorkNodeID {
			for _, output := range stage.Outputs {
				outputs[output] = struct{}{}
			}
		}
		if stage.ID == sourceWorkNodeID {
			source = stage
		}
	}
	if source == nil || len(outputs) == 0 {
		return false
	}
	for _, input := range source.Inputs {
		if _, ok := outputs[input]; ok {
			return true
		}
	}
	return false
}
