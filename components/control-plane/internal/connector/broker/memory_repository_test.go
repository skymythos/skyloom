package connectorbroker

import (
	"context"
	"sync"
)

type MemoryRepository struct {
	mu        sync.Mutex
	snapshots map[string]SourceSnapshot
}

func NewMemoryRepository() *MemoryRepository {
	return &MemoryRepository{snapshots: map[string]SourceSnapshot{}}
}

func (r *MemoryRepository) GetSnapshot(ctx context.Context, taskID, sourceID string) (SourceSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return SourceSnapshot{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	value, ok := r.snapshots[taskID+"\x00"+sourceID]
	if !ok {
		return SourceSnapshot{}, ErrNotFound
	}
	return value, nil
}

func (r *MemoryRepository) CreateSnapshot(ctx context.Context, value SourceSnapshot) (SourceSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return SourceSnapshot{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	key := value.TaskID + "\x00" + value.SourceID
	if current, ok := r.snapshots[key]; ok {
		return current, nil
	}
	r.snapshots[key] = value
	return value, nil
}

var _ Repository = (*MemoryRepository)(nil)
