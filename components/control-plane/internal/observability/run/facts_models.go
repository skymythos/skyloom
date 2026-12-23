package observabilityrun

import (
	"context"
	telemetry "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
)

type modelFactReader interface {
	ReadModels(context.Context, string, []string) (map[string][]telemetry.ModelFacts, error)
}

func (s *Service) workspaceModels(ctx context.Context, workspace string, runs []Run, models map[string]*ModelCost) error {
	for start := 0; start < len(runs); start += 200 {
		batch := runs[start:min(start+200, len(runs))]
		values, err := s.modelFactBatch(ctx, workspace, batch)
		if err != nil {
			return err
		}
		for _, run := range batch {
			facts := values[run.TaskID]
			if len(facts) == 0 {
				addModelSummary(models, run)
				continue
			}
			for _, fact := range facts {
				value := run
				value.ProviderID, value.ModelID = fact.ProviderID, fact.ModelID
				applyFacts(&value, fact.Summary)
				addModelSummary(models, value)
			}
		}
	}
	return nil
}

func addModelSummary(models map[string]*ModelCost, run Run) {
	key := run.ProviderID + "\x00" + run.ModelID
	entry := models[key]
	if entry == nil {
		entry = &ModelCost{ModelID: run.ModelID, ProviderID: run.ProviderID}
		models[key] = entry
	}
	addSummary(&entry.Summary, run)
}

func (s *Service) modelFactBatch(ctx context.Context, workspace string, batch []Run) (map[string][]telemetry.ModelFacts, error) {
	values := map[string][]telemetry.ModelFacts{}
	if reader, ok := s.Facts.(modelFactReader); ok {
		ids := make([]string, len(batch))
		for i, r := range batch {
			ids[i] = r.TaskID
		}
		var err error
		values, err = reader.ReadModels(ctx, workspace, ids)
		if err != nil {
			return nil, err
		}
	}
	return values, nil
}
