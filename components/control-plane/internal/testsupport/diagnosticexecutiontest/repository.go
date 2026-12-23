package diagnosticexecutiontest

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/diagnosticexecution"
)

type MemoryRepository struct {
	mu     sync.Mutex
	values map[string]diagnosticexecution.Receipt
}

func NewMemoryRepository() *MemoryRepository {
	return &MemoryRepository{values: make(map[string]diagnosticexecution.Receipt)}
}

func (r *MemoryRepository) Insert(_ context.Context, value diagnosticexecution.Receipt) (diagnosticexecution.Receipt, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if existing, ok := r.values[value.ID]; ok {
		if existing.Digest != value.Digest || existing.Scope != value.Scope {
			return diagnosticexecution.Receipt{}, diagnosticexecution.ErrConflict
		}
		if existing.State == "revoked" {
			return diagnosticexecution.Receipt{}, diagnosticexecution.ErrDenied
		}
		return existing, nil
	}
	value.Outcome = diagnosticexecution.ExecutionOutcome(value)
	r.values[value.ID] = value
	return value, nil
}

func (r *MemoryRepository) MarkReady(_ context.Context, id, digest string, now time.Time) (diagnosticexecution.Receipt, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	value, ok := r.values[id]
	if !ok || value.State == "revoked" || !value.ExpiresAt.After(now) {
		return diagnosticexecution.Receipt{}, diagnosticexecution.ErrDenied
	}
	if value.Digest != digest {
		return diagnosticexecution.Receipt{}, diagnosticexecution.ErrConflict
	}
	value.Ready = true
	value.Outcome = diagnosticexecution.ExecutionOutcome(value)
	r.values[id] = value
	return value, nil
}

func (r *MemoryRepository) Get(_ context.Context, id string) (diagnosticexecution.Receipt, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	value, ok := r.values[id]
	if !ok {
		return diagnosticexecution.Receipt{}, diagnosticexecution.ErrNotFound
	}
	return value, nil
}

func (r *MemoryRepository) List(_ context.Context, scope diagnosticexecution.Scope, executionID string, limit int) ([]diagnosticexecution.Receipt, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	values := make([]diagnosticexecution.Receipt, 0)
	for _, value := range r.values {
		if value.Scope == scope && (executionID == "" || value.ExecutionID == executionID) {
			values = append(values, value)
		}
	}
	return limitReceipts(values, limit), nil
}

func (r *MemoryRepository) ForOrigin(_ context.Context, query diagnosticexecution.OriginQuery) ([]diagnosticexecution.Receipt, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	values := make([]diagnosticexecution.Receipt, 0)
	for _, value := range r.values {
		if diagnosticexecution.OriginMatches(value, query) {
			values = append(values, value)
		}
	}
	sort.Slice(values, func(i, j int) bool { return values[i].ID < values[j].ID })
	if len(values) > query.Limit {
		values = values[:query.Limit]
	}
	return values, nil
}

func limitReceipts(values []diagnosticexecution.Receipt, limit int) []diagnosticexecution.Receipt {
	sort.Slice(values, func(i, j int) bool {
		if values[i].CreatedAt.Equal(values[j].CreatedAt) {
			return values[i].ID < values[j].ID
		}
		return values[i].CreatedAt.Before(values[j].CreatedAt)
	})
	if len(values) > limit {
		return values[:limit]
	}
	return values
}

func (r *MemoryRepository) ClaimPending(_ context.Context, token string, now, until time.Time, limit int) ([]diagnosticexecution.Receipt, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	values := make([]diagnosticexecution.Receipt, 0)
	for _, value := range r.values {
		pending := value.LearningState == "pending" || value.LearningState == "leased" && !value.LeaseUntil.After(now)
		if value.Phase == "terminal" && value.Ready && value.State != "revoked" && value.ExpiresAt.After(now) && pending {
			values = append(values, value)
		}
	}
	values = limitReceipts(values, limit)
	for i := range values {
		values[i].LearningState, values[i].LeaseToken, values[i].LeaseUntil = "leased", token, until
		r.values[values[i].ID] = values[i]
	}
	return values, nil
}

func (r *MemoryRepository) FinishLearning(_ context.Context, id, token string, now time.Time, state string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	value, ok := r.values[id]
	if !ok || value.State == "revoked" || value.LearningState != "leased" || value.LeaseToken != token || !value.LeaseUntil.After(now) || !value.ExpiresAt.After(now) {
		return diagnosticexecution.ErrLeaseLost
	}
	value.LearningState, value.LeaseToken, value.LeaseUntil = state, "", time.Time{}
	r.values[id] = value
	return nil
}

func (r *MemoryRepository) Expired(_ context.Context, now time.Time, limit int) ([]diagnosticexecution.Receipt, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	values := make([]diagnosticexecution.Receipt, 0)
	for _, value := range r.values {
		if !value.ExpiresAt.After(now) || value.State == "revoked" {
			values = append(values, value)
		}
	}
	return limitReceipts(values, limit), nil
}

func (r *MemoryRepository) Delete(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if value, ok := r.values[id]; ok && !value.ExpiresAt.After(time.Now().Add(-time.Minute)) {
		delete(r.values, id)
	}
	return nil
}

func (r *MemoryRepository) Revoke(_ context.Context, scope diagnosticexecution.Scope) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, value := range r.values {
		if value.Scope != scope {
			continue
		}
		value.State, value.LearningState, value.LeaseToken, value.LeaseUntil = "revoked", "skipped", "", time.Time{}
		value.Outcome = diagnosticexecution.ExecutionOutcome(value)
		r.values[id] = value
	}
	return nil
}
