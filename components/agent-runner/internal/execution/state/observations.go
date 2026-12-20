package state

import (
	"context"
	"fmt"

	run "github.com/SkyMythos-ai/fusion-harness/contracts/execution/run/v1"
	observation "github.com/SkyMythos-ai/fusion-harness/contracts/observability/v1"
)

// RecordObservation 将调用用量与同一 Attempt、writer fence 原子提交到现有 journal。
func (s *Store) RecordObservation(ctx context.Context, fence run.Fence, attempt run.Attempt, fact observation.Fact) error {
	_, err := s.mutateRun(ctx, fence, "observation.recorded", nil, func(value *run.Run) (string, error) {
		active := false
		for _, a := range value.Attempts {
			if a.ID == attempt.ID && a.Status == "running" && a.Generation == fence.ExecutionGeneration {
				active = true
			}
		}
		if !active {
			return "", ErrRunConflict
		}
		fact.WorkspaceID, fact.ExecutionID, fact.NodeID, fact.AttemptID = value.WorkspaceID, value.RunID, attempt.NodeID, attempt.ID
		fact.ID = fmt.Sprintf("%s/%s/%s", fact.Kind, attempt.ID, fact.ID)
		if err := fact.Validate(); err != nil {
			return "", err
		}
		for _, existing := range value.Observations {
			if existing.ID == fact.ID {
				return "", errJournalUnchanged
			}
		}
		value.Observations = append(value.Observations, fact)
		return attempt.ID, nil
	})
	return err
}

// ImportObservationBaseline 升级旧 journal 时只追加一次历史基线，不重算或覆盖已存在的调用。
func (s *Store) ImportObservationBaseline(ctx context.Context, fence run.Fence, facts []observation.Fact) (run.Run, error) {
	return s.mutateRun(ctx, fence, "observation.imported", nil, func(value *run.Run) (string, error) { return "", appendObservationBaseline(value, facts) })
}

func appendObservationBaseline(value *run.Run, facts []observation.Fact) error {
	seen := map[string]bool{}
	for _, f := range value.Observations {
		seen[f.ID] = true
	}
	changed := false
	for _, f := range facts {
		if err := validateObservationBaseline(f, *value); err != nil {
			return err
		}
		if !seen[f.ID] {
			value.Observations = append(value.Observations, f)
			seen[f.ID] = true
			changed = true
		}
	}
	if !changed {
		return errJournalUnchanged
	}
	return nil
}
func validateObservationBaseline(f observation.Fact, value run.Run) error {
	if f.Kind != "baseline_usage" || f.ExecutionID != value.RunID || f.WorkspaceID != value.WorkspaceID {
		return ErrRunConflict
	}
	return f.Validate()
}
