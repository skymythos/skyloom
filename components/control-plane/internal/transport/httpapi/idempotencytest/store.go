package idempotencytest

import (
	"context"
	"sync"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/idempotency"
)

type memoryEntry struct {
	digest string
	replay *idempotency.Replay
}

type MemoryStore struct {
	mu      sync.Mutex
	entries map[idempotency.Identity]memoryEntry
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{entries: make(map[idempotency.Identity]memoryEntry)}
}

func (store *MemoryStore) Begin(_ context.Context, identity idempotency.Identity, digest string) (*idempotency.Replay, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	entry, exists := store.entries[identity]
	if !exists {
		store.entries[identity] = memoryEntry{digest: digest}
		return nil, nil
	}
	if entry.digest != digest {
		return nil, idempotency.ErrConflict
	}
	if entry.replay == nil {
		return nil, idempotency.ErrInProgress
	}
	if idempotency.RetryProjectPurge(identity, entry.replay.Status) {
		store.entries[identity] = memoryEntry{digest: digest}
		return nil, nil
	}
	value := *entry.replay
	value.Body = append([]byte(nil), entry.replay.Body...)
	return &value, nil
}

func (store *MemoryStore) Complete(_ context.Context, identity idempotency.Identity, digest string, replay idempotency.Replay) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	entry, exists := store.entries[identity]
	if !exists || entry.digest != digest {
		return idempotency.ErrConflict
	}
	replay.Body = append([]byte(nil), replay.Body...)
	entry.replay = &replay
	store.entries[identity] = entry
	return nil
}

func (store *MemoryStore) EntryCount() int {
	store.mu.Lock()
	defer store.mu.Unlock()
	return len(store.entries)
}
