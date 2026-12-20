package knowledgesynctest

import (
	"context"
	"crypto/subtle"
	"fmt"
	"sort"

	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
)

type rootWriteKey struct{}
type rootWriteScope struct {
	owner any
	id    string
}

func (r *MemoryRepository) ListRecentRuns(ctx context.Context, rootID string, limit int) ([]documentsync.SyncRun, error) {
	if limit < 1 || limit > 1000 {
		return nil, documentsync.ErrInvalid
	}
	values, err := r.ListRuns(ctx, rootID)
	if err != nil {
		return nil, err
	}
	sort.Slice(values, func(i, j int) bool {
		if values[i].StartedAt.Equal(values[j].StartedAt) {
			return values[i].ID > values[j].ID
		}
		return values[i].StartedAt.After(values[j].StartedAt)
	})
	if len(values) > limit {
		values = values[:limit]
	}
	return values, nil
}

func (r *MemoryRepository) ListCapabilities(context.Context) ([]documentsync.Capability, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	result := make([]documentsync.Capability, 0, len(r.capabilities))
	for _, value := range r.capabilities {
		result = append(result, value)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ConnectorID < result[j].ConnectorID })
	return result, nil
}

func (r *MemoryRepository) SaveCapability(ctx context.Context, value documentsync.Capability, expected uint64) (documentsync.Capability, error) {
	if blank(value.ConnectorID) {
		return documentsync.Capability{}, documentsync.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return documentsync.Capability{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.capabilities[value.ConnectorID].Revision != expected {
		return documentsync.Capability{}, documentsync.ErrRevision
	}
	value.Revision = expected + 1
	r.capabilities[value.ConnectorID] = value
	return value, nil
}

func (r *MemoryRepository) RecordStoppedRun(_ context.Context, run documentsync.SyncRun, lease documentsync.Lease) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if current, ok := r.leases[run.RootID]; ok && (current.Token != lease.Token || current.Owner != lease.Owner) {
		return documentsync.ErrLeaseLost
	}
	for index, previous := range r.runs[run.RootID] {
		if previous.ID == run.ID && previous.Status == documentsync.RunRunning {
			r.runs[run.RootID][index] = cloneRun(run)
			return nil
		}
	}
	return nil
}

func (r *MemoryRepository) WithRootWrite(ctx context.Context, id string, fn func(context.Context) error) error {
	if blank(id) || fn == nil {
		return documentsync.ErrInvalid
	}
	scope, _ := ctx.Value(rootWriteKey{}).(rootWriteScope)
	if scope.owner != nil {
		if scope.owner != r || scope.id != id {
			return fmt.Errorf("%w: nested synchronization write must use the same root", documentsync.ErrInvalid)
		}
		return fn(ctx)
	}
	lock, _ := r.writeLocks.LoadOrStore(id, make(chan struct{}, 1))
	gate := lock.(chan struct{})
	if err := takeWriteSlot(ctx, gate); err != nil {
		return err
	}
	defer func() { <-gate }()
	return fn(context.WithValue(ctx, rootWriteKey{}, rootWriteScope{owner: r, id: id}))
}

func takeWriteSlot(ctx context.Context, slot chan struct{}) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case slot <- struct{}{}:
		if err := ctx.Err(); err != nil {
			<-slot
			return err
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *MemoryRepository) MutateRoot(ctx context.Context, id string, change func(documentsync.SourceRoot) (documentsync.SourceRoot, error)) (result documentsync.SourceRoot, err error) {
	if change == nil {
		return documentsync.SourceRoot{}, documentsync.ErrInvalid
	}
	err = r.WithRootWrite(ctx, id, func(scoped context.Context) error {
		current, getErr := r.GetRoot(scoped, id)
		if getErr != nil {
			return getErr
		}
		next, changeErr := change(cloneRoot(current))
		if changeErr != nil {
			return changeErr
		}
		if next.ID != id {
			return documentsync.ErrInvalid
		}
		result, changeErr = r.SaveRoot(scoped, next, current.Revision)
		return changeErr
	})
	return result, err
}

func (r *MemoryRepository) GetImportToken(ctx context.Context, task string) (documentsync.ImportToken, error) {
	if err := ctx.Err(); err != nil {
		return documentsync.ImportToken{}, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	v, ok := r.importTokens[task]
	if !ok {
		return documentsync.ImportToken{}, documentsync.ErrNotFound
	}
	return cloneImportToken(v), nil
}

func (r *MemoryRepository) FindImportToken(ctx context.Context, hash []byte) (documentsync.ImportToken, error) {
	if err := ctx.Err(); err != nil {
		return documentsync.ImportToken{}, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, v := range r.importTokens {
		if subtle.ConstantTimeCompare(v.SecretHash, hash) == 1 {
			return cloneImportToken(v), nil
		}
	}
	return documentsync.ImportToken{}, documentsync.ErrNotFound
}

func (r *MemoryRepository) SaveImportToken(ctx context.Context, v documentsync.ImportToken, expected string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.importTokens[v.TaskID].ID != expected {
		return documentsync.ErrRevision
	}
	if r.importTokens == nil {
		r.importTokens = map[string]documentsync.ImportToken{}
	}
	r.importTokens[v.TaskID] = cloneImportToken(v)
	return nil
}

func cloneImportToken(v documentsync.ImportToken) documentsync.ImportToken {
	v.SecretHash = append([]byte(nil), v.SecretHash...)
	if v.RevokedAt != nil {
		t := *v.RevokedAt
		v.RevokedAt = &t
	}
	return v
}

var _ documentsync.TaskRepository = (*MemoryRepository)(nil)
