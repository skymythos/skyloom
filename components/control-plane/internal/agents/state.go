package agentsservice

import (
	"context"
	"encoding/json"
	"errors"
	"maps"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

func stateInputSupplied(def automation.Definition, inputs map[string]any) bool {
	if def.State == nil {
		return false
	}
	_, exists := inputs[def.State.Input]
	return exists
}

func reservedStateInput(def automation.Definition, name string) bool {
	return def.State != nil && def.State.Input == name
}

func (s *Service) admitRunState(ctx context.Context, def automation.Definition, inputs map[string]any) (map[string]any, *automation.RunState, error) {
	return s.loadRunState(ctx, def, inputs)
}

func (s *Service) loadRunState(ctx context.Context, def automation.Definition, inputs map[string]any) (map[string]any, *automation.RunState, error) {
	if def.State == nil {
		return inputs, nil, nil
	}
	nodeID, outputName, outputField, _, _ := automation.StateBindingDetails(def)
	prior, err := s.Store.LatestSuccessfulRun(ctx, def.WorkspaceID, def.ID)
	if errors.Is(err, ErrNotFound) {
		return inputs, &automation.RunState{Status: "empty"}, nil
	}
	if err != nil {
		return nil, nil, err
	}
	state := &automation.RunState{FromRunID: prior.ID, Status: "empty"}
	value, found := stateOutput(prior, nodeID, outputName)
	if !found {
		return inputs, state, nil
	}
	size, validJSON := stateValueSize(value)
	if !validJSON || size > 64<<10 {
		state.Status = "dropped_too_large"
		return inputs, state, nil
	}
	if !automation.MatchesFieldType(outputField.Type, value) {
		state.Status = "dropped_type"
		return inputs, state, nil
	}
	loaded := maps.Clone(inputs)
	loaded[def.State.Input] = value
	state.Status = "loaded"
	return loaded, state, nil
}

func stateValueSize(value any) (int, bool) {
	raw, err := json.Marshal(value)
	return len(raw), err == nil
}

func stateOutput(run automation.Run, nodeID, outputName string) (any, bool) {
	for _, node := range run.Nodes {
		if node.ID == nodeID && node.Status == "succeeded" {
			value, ok := node.Output[outputName]
			return value, ok
		}
	}
	return nil, false
}
