package observabilityruntest

import (
	"context"
	"sync"

	observabilityrun "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	observation "github.com/SkyMythos-ai/fusion-harness/contracts/observability/v1"
)

type MemoryRepository struct {
	mu     sync.RWMutex
	values map[string]observabilityrun.Run
}

func NewMemoryRepository() *MemoryRepository {
	return &MemoryRepository{values: map[string]observabilityrun.Run{}}
}

func (r *MemoryRepository) Upsert(_ context.Context, run observabilityrun.Run) (observabilityrun.Run, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if current, ok := r.values[run.RunID]; ok {
		run = observabilityrun.PreserveSourceFields(current, run)
		run = observabilityrun.PreserveExecutionLifecycle(current, run)
		run.PendingFacts = current.PendingFacts
	}
	r.values[run.RunID] = run
	return run, nil
}

func (r *MemoryRepository) ApplySourceSnapshot(_ context.Context, run observabilityrun.Run) (observabilityrun.Run, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, current := range r.values {
		if current.TaskID == run.TaskID && current.RunID != run.RunID {
			return observabilityrun.Run{}, observabilityrun.ErrSourceConflict
		}
	}
	if current, ok := r.values[run.RunID]; ok {
		var err error
		run, err = observabilityrun.ApplySource(current, run)
		if err != nil {
			return observabilityrun.Run{}, err
		}
	}
	r.values[run.RunID] = run
	return run, nil
}

func (r *MemoryRepository) Get(_ context.Context, runID string) (observabilityrun.Run, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	run, ok := r.values[runID]
	if !ok {
		return observabilityrun.Run{}, observabilityrun.ErrRunNotFound
	}
	return run, nil
}

func (r *MemoryRepository) GetByTask(_ context.Context, taskID string) (observabilityrun.Run, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, run := range r.values {
		if run.TaskID == taskID {
			return run, nil
		}
	}
	return observabilityrun.Run{}, observabilityrun.ErrRunNotFound
}

func (r *MemoryRepository) List(_ context.Context, workspaceID string) ([]observabilityrun.Run, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	values := []observabilityrun.Run{}
	for _, run := range r.values {
		if run.WorkspaceID == workspaceID {
			values = append(values, run)
		}
	}
	return values, nil
}

func (r *MemoryRepository) AppendFacts(_ context.Context, id string, facts []observation.Fact) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	run, ok := r.values[id]
	if !ok {
		return observabilityrun.ErrRunNotFound
	}
	seen := map[string]bool{}
	for _, f := range run.PendingFacts {
		seen[observabilityrun.FactIdentity(f)] = true
	}
	for _, f := range facts {
		if !seen[observabilityrun.FactIdentity(f)] {
			run.PendingFacts = append(run.PendingFacts, f)
			seen[observabilityrun.FactIdentity(f)] = true
		}
	}
	r.values[id] = run
	return nil
}

func (r *MemoryRepository) AcknowledgeFacts(_ context.Context, id string, facts []observation.Fact) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	run, ok := r.values[id]
	if !ok {
		return observabilityrun.ErrRunNotFound
	}
	acked := map[string]bool{}
	for _, f := range facts {
		acked[observabilityrun.FactIdentity(f)] = true
	}
	var pending []observation.Fact
	for _, f := range run.PendingFacts {
		if !acked[observabilityrun.FactIdentity(f)] {
			pending = append(pending, f)
		}
	}
	run.PendingFacts = pending
	r.values[id] = run
	return nil
}

func (r *MemoryRepository) PendingFacts(_ context.Context) ([]observabilityrun.Run, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var result []observabilityrun.Run
	for _, run := range r.values {
		if len(run.PendingFacts) > 0 {
			result = append(result, run)
		}
		if len(result) == 20 {
			break
		}
	}
	return result, nil
}
