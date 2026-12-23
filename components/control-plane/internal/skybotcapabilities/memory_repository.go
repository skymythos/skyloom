package skybotcapabilities

import (
	"context"
	"slices"
	"sync"
	"time"
)

type memoryUserState struct {
	revision uint64
	items    map[string]InstalledCapabilityRecord
}

// MemoryRepository 提供并发安全的内存实现，供单元测试与零外部依赖冒烟栈使用。
type MemoryRepository struct {
	mu    sync.Mutex
	users map[string]*memoryUserState
}

// NewMemoryRepository 创建内存版 SkyBot 能力安装仓储。
func NewMemoryRepository() *MemoryRepository {
	return &MemoryRepository{users: map[string]*memoryUserState{}}
}

func (r *MemoryRepository) ensureUser(userID string) *memoryUserState {
	state := r.users[userID]
	if state == nil {
		state = &memoryUserState{items: map[string]InstalledCapabilityRecord{}}
		r.users[userID] = state
	}
	return state
}

func recordKey(kind, capabilityID string) string {
	return kind + "\x00" + capabilityID
}

func (r *MemoryRepository) List(_ context.Context, userID string) ([]InstalledCapabilityRecord, uint64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	state := r.users[userID]
	if state == nil {
		return []InstalledCapabilityRecord{}, 0, nil
	}
	out := make([]InstalledCapabilityRecord, 0, len(state.items))
	for _, item := range state.items {
		out = append(out, item)
	}
	slices.SortFunc(out, compareInstalledCapabilities)
	return out, state.revision, nil
}

func compareInstalledCapabilities(a, b InstalledCapabilityRecord) int {
	if !a.InstalledAt.Equal(b.InstalledAt) {
		return a.InstalledAt.Compare(b.InstalledAt)
	}
	if a.Kind != b.Kind {
		if a.Kind < b.Kind {
			return -1
		}
		return 1
	}
	switch {
	case a.CapabilityID < b.CapabilityID:
		return -1
	case a.CapabilityID > b.CapabilityID:
		return 1
	default:
		return 0
	}
}

func (r *MemoryRepository) Upsert(_ context.Context, record InstalledCapabilityRecord) (uint64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	state := r.ensureUser(record.UserID)
	key := recordKey(record.Kind, record.CapabilityID)
	if existing, ok := state.items[key]; ok {
		record.InstalledAt = existing.InstalledAt
	}
	state.items[key] = record
	state.revision++
	return state.revision, nil
}

func (r *MemoryRepository) SetEnabled(_ context.Context, userID, kind, capabilityID string, enabled bool, now time.Time) (uint64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	state := r.users[userID]
	if state == nil {
		return 0, ErrNotFound
	}
	key := recordKey(kind, capabilityID)
	item, ok := state.items[key]
	if !ok {
		return 0, ErrNotFound
	}
	item.Enabled = enabled
	item.UpdatedAt = now
	state.items[key] = item
	state.revision++
	return state.revision, nil
}

func (r *MemoryRepository) Delete(_ context.Context, userID, kind, capabilityID string, _ time.Time) (uint64, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	state := r.users[userID]
	if state == nil {
		return 0, false, nil
	}
	key := recordKey(kind, capabilityID)
	if _, ok := state.items[key]; !ok {
		return state.revision, false, nil
	}
	delete(state.items, key)
	state.revision++
	return state.revision, true, nil
}
