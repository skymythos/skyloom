package localconnectortest

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/localconnector"
)

type memoryPairing struct {
	userID     string
	expiresAt  time.Time
	consumedAt *time.Time
}

type MemoryRepository struct {
	mu       sync.Mutex
	pairings map[string]memoryPairing
	bindings map[string]localconnector.Binding
	stagings map[string]localconnector.ImportStaging
	jobs     map[string]localconnector.Job
}

func NewMemoryRepository() *MemoryRepository {
	return &MemoryRepository{
		pairings: map[string]memoryPairing{},
		bindings: map[string]localconnector.Binding{},
		stagings: map[string]localconnector.ImportStaging{},
		jobs:     map[string]localconnector.Job{},
	}
}

func (r *MemoryRepository) CreatePairing(_ context.Context, userID, codeHash string, expiresAt, _ time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pairings[codeHash] = memoryPairing{userID: userID, expiresAt: expiresAt}
	return nil
}

func (r *MemoryRepository) ConsumePairingAndUpsertBinding(_ context.Context, codeHash string, binding localconnector.Binding, now time.Time) (localconnector.Binding, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.pairings[codeHash]
	if !ok || p.consumedAt != nil || !p.expiresAt.After(now) {
		return localconnector.Binding{}, localconnector.ErrPairingInvalid
	}
	ts := now
	p.consumedAt = &ts
	r.pairings[codeHash] = p

	existing, had := r.bindings[p.userID]
	rev := uint64(1)
	dirs := []localconnector.DispatchedDirectory{}
	created := now
	if had {
		rev = existing.Revision + 1
		if existing.DispatchedDirectories != nil {
			dirs = append(dirs, existing.DispatchedDirectories...)
		}
		created = existing.CreatedAt
	}
	saved := localconnector.Binding{
		UserID: p.userID, DeviceID: binding.DeviceID, DeviceName: binding.DeviceName,
		OS: binding.OS, Arch: binding.Arch, Version: binding.Version, TokenHash: binding.TokenHash,
		DispatchedDirectories: dirs, Revision: rev, Online: false, DisabledReason: "",
		CreatedAt: created, UpdatedAt: now,
	}
	r.bindings[p.userID] = saved
	return saved, nil
}

func (r *MemoryRepository) GetBinding(_ context.Context, userID string) (localconnector.Binding, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	b, ok := r.bindings[userID]
	if !ok {
		return localconnector.Binding{}, localconnector.ErrNotFound
	}
	b.DispatchedDirectories = append([]localconnector.DispatchedDirectory(nil), b.DispatchedDirectories...)
	return b, nil
}

func (r *MemoryRepository) FindBindingByTokenHash(_ context.Context, tokenHash string) (localconnector.Binding, error) {
	if tokenHash == "" {
		return localconnector.Binding{}, localconnector.ErrNotFound
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, b := range r.bindings {
		if b.TokenHash == tokenHash {
			b.DispatchedDirectories = append([]localconnector.DispatchedDirectory(nil), b.DispatchedDirectories...)
			return b, nil
		}
	}
	return localconnector.Binding{}, localconnector.ErrNotFound
}

func (r *MemoryRepository) UpdatePresence(_ context.Context, userID string, online bool, seenAt time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	b, ok := r.bindings[userID]
	if !ok || b.TokenHash == "" {
		return nil
	}
	b.Online, b.LastSeenAt, b.UpdatedAt = online, &seenAt, seenAt
	r.bindings[userID] = b
	return nil
}

func (r *MemoryRepository) SaveWorkspaces(_ context.Context, userID string, expectedRevision uint64, dirs []localconnector.DispatchedDirectory, now time.Time) (localconnector.Binding, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	b, ok := r.bindings[userID]
	if !ok {
		return localconnector.Binding{}, localconnector.ErrNotFound
	}
	if b.Revision != expectedRevision || b.TokenHash == "" {
		return localconnector.Binding{}, localconnector.ErrRevisionConflict
	}
	b.DispatchedDirectories = append([]localconnector.DispatchedDirectory(nil), dirs...)
	b.Revision++
	b.UpdatedAt = now
	r.bindings[userID] = b
	return b, nil
}

func (r *MemoryRepository) DeleteBinding(_ context.Context, userID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.bindings, userID)
	return nil
}

func (r *MemoryRepository) DisableBinding(_ context.Context, userID, reason string, now time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	b, ok := r.bindings[userID]
	if !ok {
		return nil
	}
	b.TokenHash, b.Online, b.DisabledReason, b.Revision, b.UpdatedAt = "", false, reason, b.Revision+1, now
	r.bindings[userID] = b
	return nil
}

func (r *MemoryRepository) SaveImportStaging(_ context.Context, staging localconnector.ImportStaging) (localconnector.ImportStaging, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	copied := staging
	copied.Manifest = append(json.RawMessage(nil), staging.Manifest...)
	r.stagings[staging.UserID] = copied
	return copied, nil
}

func (r *MemoryRepository) GetImportStaging(_ context.Context, userID string, now time.Time) (localconnector.ImportStaging, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	st, ok := r.stagings[userID]
	if !ok || !st.ExpiresAt.After(now) {
		return localconnector.ImportStaging{}, localconnector.ErrNotFound
	}
	st.Manifest = append(json.RawMessage(nil), st.Manifest...)
	return st, nil
}

func (r *MemoryRepository) ClearImportStaging(_ context.Context, userID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.stagings, userID)
	return nil
}
