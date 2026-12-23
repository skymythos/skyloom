package openapikeytest

import (
	"bytes"
	"context"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/openapikey"
)

type MemoryStore struct {
	mu      sync.RWMutex
	records map[string]openapikey.StoredRecord
	events  map[string][]openapikey.Event
	nextSeq int64
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		records: make(map[string]openapikey.StoredRecord),
		events:  make(map[string][]openapikey.Event),
	}
}

func (m *MemoryStore) SeedLegacyForTest(record openapikey.StoredRecord) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.records[record.Key.ID] = cloneStoredRecord(record)
}

func (m *MemoryStore) Create(_ context.Context, input openapikey.CreateRecordInput) (openapikey.Key, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, dup := m.records[input.Key.ID]; dup {
		return openapikey.Key{}, openapikey.ErrConflict
	}
	active := 0
	for _, rec := range m.records {
		if rec.Key.WorkspaceID == input.Key.WorkspaceID && rec.Key.RevokedAt == nil {
			active++
		}
	}
	if active >= openapikey.MaxActiveKeysPerWorkspace {
		return openapikey.Key{}, openapikey.ErrLimitReached
	}
	stored := cloneStoredRecord(openapikey.StoredRecord{Key: input.Key, SecretHash: input.SecretHash})
	m.records[stored.Key.ID] = stored
	m.appendEventLocked(input.Event)
	return cloneKey(stored.Key), nil
}

func (m *MemoryStore) Get(_ context.Context, workspaceID, keyID string) (openapikey.Key, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	rec, ok := m.records[keyID]
	if !ok || rec.Key.WorkspaceID != workspaceID {
		return openapikey.Key{}, openapikey.ErrNotFound
	}
	return cloneKey(rec.Key), nil
}

func (m *MemoryStore) ListWorkspace(_ context.Context, workspaceID string) ([]openapikey.Key, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]openapikey.Key, 0)
	for _, rec := range m.records {
		if rec.Key.WorkspaceID == workspaceID {
			out = append(out, cloneKey(rec.Key))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].ID > out[j].ID
	})
	return out, nil
}

func (m *MemoryStore) ListEvents(_ context.Context, workspaceID, keyID string, limit int) ([]openapikey.Event, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	rec, ok := m.records[keyID]
	if !ok || rec.Key.WorkspaceID != workspaceID {
		return nil, openapikey.ErrNotFound
	}
	src := m.events[keyID]
	if limit <= 0 || limit > len(src) {
		limit = len(src)
	}
	out := make([]openapikey.Event, 0, limit)
	for i := len(src) - 1; i >= len(src)-limit; i-- {
		out = append(out, src[i])
	}
	return out, nil
}

func (m *MemoryStore) GetForAuthByID(_ context.Context, keyID string) (openapikey.StoredRecord, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	rec, ok := m.records[keyID]
	if !ok {
		return openapikey.StoredRecord{}, openapikey.ErrNotFound
	}
	return cloneStoredRecord(rec), nil
}

func (m *MemoryStore) GetForAuthByHash(_ context.Context, secretHash []byte) (openapikey.StoredRecord, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, rec := range m.records {
		if bytes.Equal(rec.SecretHash, secretHash) {
			return cloneStoredRecord(rec), nil
		}
	}
	return openapikey.StoredRecord{}, openapikey.ErrNotFound
}

func (m *MemoryStore) Update(_ context.Context, input openapikey.UpdateRecordInput) (openapikey.Key, error) {
	return m.mutateCAS(input.WorkspaceID, input.KeyID, input.ExpectedRevision, input.Event, func(rec *openapikey.StoredRecord) {
		rec.Key.Name = input.Name
		rec.Key.Description = input.Description
		rec.Key.Grants = cloneGrants(input.Grants)
	})
}

func (m *MemoryStore) Renew(_ context.Context, input openapikey.RenewRecordInput) (openapikey.Key, error) {
	return m.mutateCAS(input.WorkspaceID, input.KeyID, input.ExpectedRevision, input.Event, func(rec *openapikey.StoredRecord) {
		rec.Key.ExpiresAt = input.ExpiresAt
	})
}

func (m *MemoryStore) Rotate(_ context.Context, input openapikey.RotateRecordInput) (openapikey.Key, error) {
	return m.mutateCAS(input.WorkspaceID, input.KeyID, input.ExpectedRevision, input.Event, func(rec *openapikey.StoredRecord) {
		rec.Key.DisplayPrefix = input.DisplayPrefix
		rec.Key.HashScheme = input.HashScheme
		rec.SecretHash = slices.Clone(input.SecretHash)
		if input.ExpiresAt != nil {
			rec.Key.ExpiresAt = *input.ExpiresAt
		}
	})
}

func (m *MemoryStore) Revoke(_ context.Context, input openapikey.RevokeRecordInput) (openapikey.Key, error) {
	return m.mutateCAS(input.WorkspaceID, input.KeyID, input.ExpectedRevision, input.Event, func(rec *openapikey.StoredRecord) {
		at := input.RevokedAt
		rec.Key.RevokedAt = &at
		rec.Key.RevokedBy = input.RevokedBy
	})
}

func (m *MemoryStore) RebindOwner(_ context.Context, input openapikey.RebindOwnerRecordInput) (openapikey.Key, error) {
	return m.mutateCAS(input.WorkspaceID, input.KeyID, input.ExpectedRevision, input.Event, func(rec *openapikey.StoredRecord) {
		rec.Key.CreatedBy = input.NewOwnerID
	})
}

func (m *MemoryStore) TouchLastUsed(_ context.Context, keyID string, at time.Time, threshold time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.records[keyID]
	if !ok {
		return nil
	}
	if rec.Key.LastUsedAt != nil && rec.Key.LastUsedAt.After(threshold) {
		return nil
	}
	touched := at
	rec.Key.LastUsedAt = &touched
	m.records[keyID] = rec
	return nil
}

func (m *MemoryStore) mutateCAS(workspaceID, keyID string, expectedRev int64, event openapikey.Event, apply func(*openapikey.StoredRecord)) (openapikey.Key, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.records[keyID]
	if !ok || rec.Key.WorkspaceID != workspaceID {
		return openapikey.Key{}, openapikey.ErrNotFound
	}
	if rec.Key.RevokedAt != nil {
		return openapikey.Key{}, openapikey.ErrRevokedImmutable
	}
	if rec.Key.Revision != expectedRev {
		return openapikey.Key{}, openapikey.ErrConflict
	}
	apply(&rec)
	rec.Key.Revision++
	m.records[keyID] = cloneStoredRecord(rec)
	event.Revision = rec.Key.Revision
	m.appendEventLocked(event)
	return cloneKey(rec.Key), nil
}

func (m *MemoryStore) appendEventLocked(event openapikey.Event) {
	m.nextSeq++
	event.ID = m.nextSeq
	m.events[event.KeyID] = append(m.events[event.KeyID], event)
}

func cloneStoredRecord(src openapikey.StoredRecord) openapikey.StoredRecord {
	return openapikey.StoredRecord{
		Key:        cloneKey(src.Key),
		SecretHash: slices.Clone(src.SecretHash),
	}
}

func cloneKey(src openapikey.Key) openapikey.Key {
	out := src
	out.Grants = cloneGrants(src.Grants)
	if src.LastUsedAt != nil {
		v := *src.LastUsedAt
		out.LastUsedAt = &v
	}
	if src.RevokedAt != nil {
		v := *src.RevokedAt
		out.RevokedAt = &v
	}
	if src.LegacyConstraints != nil {
		v := *src.LegacyConstraints
		out.LegacyConstraints = &v
	}
	return out
}

func cloneGrants(src []openapikey.Grant) []openapikey.Grant {
	if src == nil {
		return nil
	}
	out := make([]openapikey.Grant, len(src))
	for i, g := range src {
		out[i] = openapikey.Grant{
			Scope:        g.Scope,
			ResourceType: g.ResourceType,
			ResourceIDs:  slices.Clone(g.ResourceIDs),
			Resources:    slices.Clone(g.Resources),
		}
	}
	return out
}
