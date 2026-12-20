package runtimesnapshottest

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	runtimesnapshot "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/snapshot"
)

type MemoryStore struct {
	mu       sync.RWMutex
	contents map[string][]byte
}

func NewMemoryStore() *MemoryStore { return &MemoryStore{contents: make(map[string][]byte)} }

func (store *MemoryStore) Put(ctx context.Context, digest string, content []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !runtimesnapshot.ValidDigest(digest) || runtimesnapshot.SHA256(content) != digest {
		return fmt.Errorf("%w: blob digest does not match content", runtimesnapshot.ErrInvalid)
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if current, exists := store.contents[digest]; exists && string(current) != string(content) {
		return fmt.Errorf("%w: existing blob differs", runtimesnapshot.ErrInvalid)
	}
	store.contents[digest] = append([]byte(nil), content...)
	return nil
}

func (store *MemoryStore) Get(ctx context.Context, digest string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	store.mu.RLock()
	content, found := store.contents[digest]
	store.mu.RUnlock()
	if !found {
		return nil, runtimesnapshot.ErrNotFound
	}
	return append([]byte(nil), content...), nil
}

func (store *MemoryStore) Exists(ctx context.Context, digest string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	store.mu.RLock()
	_, found := store.contents[digest]
	store.mu.RUnlock()
	return found, nil
}

func (store *MemoryStore) Delete(ctx context.Context, digest string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	store.mu.Lock()
	delete(store.contents, digest)
	store.mu.Unlock()
	return nil
}

type MemoryCatalog struct {
	mu      sync.RWMutex
	records map[string]runtimesnapshot.SnapshotRecord
}

func NewMemoryCatalog() *MemoryCatalog {
	return &MemoryCatalog{records: make(map[string]runtimesnapshot.SnapshotRecord)}
}

func (catalog *MemoryCatalog) Put(ctx context.Context, record runtimesnapshot.SnapshotRecord) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.TrimSpace(record.ID) == "" {
		return fmt.Errorf("%w: snapshot record ID is required", runtimesnapshot.ErrInvalid)
	}
	catalog.mu.Lock()
	catalog.records[record.ID] = record.Clone()
	catalog.mu.Unlock()
	return nil
}

func (catalog *MemoryCatalog) Get(ctx context.Context, id string) (runtimesnapshot.SnapshotRecord, bool, error) {
	if err := ctx.Err(); err != nil {
		return runtimesnapshot.SnapshotRecord{}, false, err
	}
	catalog.mu.RLock()
	record, found := catalog.records[id]
	catalog.mu.RUnlock()
	return record.Clone(), found, nil
}

func (catalog *MemoryCatalog) List(ctx context.Context, taskID string) ([]runtimesnapshot.SnapshotRecord, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(taskID) == "" {
		return nil, fmt.Errorf("%w: task ID is required", runtimesnapshot.ErrInvalid)
	}
	catalog.mu.RLock()
	records := make([]runtimesnapshot.SnapshotRecord, 0)
	for _, record := range catalog.records {
		if record.Status != runtimesnapshot.SnapshotSoftDeleted && record.Manifest.TaskID == taskID {
			records = append(records, record.Clone())
		}
	}
	catalog.mu.RUnlock()
	runtimesnapshot.SortSnapshotRecords(records)
	return records, nil
}

func (catalog *MemoryCatalog) SoftDelete(ctx context.Context, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	catalog.mu.Lock()
	defer catalog.mu.Unlock()
	record, found := catalog.records[id]
	if !found {
		return runtimesnapshot.ErrNotFound
	}
	record.Status = runtimesnapshot.SnapshotSoftDeleted
	record.UpdatedAt = time.Now().UTC()
	catalog.records[id] = record.Clone()
	return nil
}
