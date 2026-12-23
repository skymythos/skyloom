package personalmemorytest

import (
	"context"
	"time"

	"github.com/google/uuid"

	memory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"

	"sort"
	"sync"
)

type Repository struct {
	mu               sync.RWMutex
	memories         map[string]map[string][]memory.Memory
	settings         map[string]memory.Settings
	profiles         map[string]map[string][]memory.AgentProfile
	snapshots        map[string]memory.Snapshot
	recalls          map[string]memory.RecallEvent
	evidence         map[string]memory.MemoryEvidence
	evidenceByKey    map[string]string
	distillationJobs map[string]memory.DistillationJob
	tombstones       map[string]bool
}

func New() *Repository {
	return &Repository{memories: map[string]map[string][]memory.Memory{}, settings: map[string]memory.Settings{}, profiles: map[string]map[string][]memory.AgentProfile{}, snapshots: map[string]memory.Snapshot{}, recalls: map[string]memory.RecallEvent{}, evidence: map[string]memory.MemoryEvidence{}, evidenceByKey: map[string]string{}, distillationJobs: map[string]memory.DistillationJob{}, tombstones: map[string]bool{}}
}

func (r *Repository) SaveEvidenceAndEnqueue(ctx context.Context, evidence memory.MemoryEvidence, job memory.DistillationJob) (memory.MemoryEvidence, error) {
	if err := ctx.Err(); err != nil {
		return memory.MemoryEvidence{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	idempotencyKey := evidence.UserID + "\x00" + evidence.IdempotencyKey
	if existingID, ok := r.evidenceByKey[idempotencyKey]; ok {
		existing := r.evidence[evidence.UserID+"\x00"+existingID]
		if existing.SHA256 != evidence.SHA256 {
			return memory.MemoryEvidence{}, memory.ErrRevisionConflict
		}
		return cloneEvidence(existing), nil
	}
	r.evidence[evidence.UserID+"\x00"+evidence.ID] = cloneEvidence(evidence)
	r.evidenceByKey[idempotencyKey] = evidence.ID
	r.distillationJobs[job.ID] = cloneDistillationJob(job)
	return cloneEvidence(evidence), nil
}

func (r *Repository) GetEvidence(ctx context.Context, userID, id string) (memory.MemoryEvidence, error) {
	if err := ctx.Err(); err != nil {
		return memory.MemoryEvidence{}, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	value, ok := r.evidence[userID+"\x00"+id]
	if !ok {
		return memory.MemoryEvidence{}, memory.ErrNotFound
	}
	return cloneEvidence(value), nil
}

func cloneEvidence(value memory.MemoryEvidence) memory.MemoryEvidence {
	if value.ExpiresAt != nil {
		expires := *value.ExpiresAt
		value.ExpiresAt = &expires
	}
	return value
}

func cloneDistillationJob(value memory.DistillationJob) memory.DistillationJob {
	value.EvidenceIDs = append([]string(nil), value.EvidenceIDs...)
	value.ResultRefs = append([]memory.DistillationResultRef(nil), value.ResultRefs...)

	return value
}

func (r *Repository) ListMemories(ctx context.Context, userID string) ([]memory.Memory, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return orderedHeads(r.memories[userID], cloneMemory, func(v memory.Memory) time.Time { return v.UpdatedAt }), nil
}

func (r *Repository) GetMemory(ctx context.Context, userID, id string) (memory.Memory, error) {
	if err := ctx.Err(); err != nil {
		return memory.Memory{}, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	revisions := r.memories[userID][id]
	if len(revisions) == 0 {
		return memory.Memory{}, memory.ErrNotFound
	}
	return cloneMemory(revisions[len(revisions)-1]), nil
}

func (r *Repository) History(ctx context.Context, userID, id string) ([]memory.Memory, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	revisions := r.memories[userID][id]
	if len(revisions) == 0 {
		return nil, memory.ErrNotFound
	}
	values := make([]memory.Memory, len(revisions))
	for index := range revisions {
		values[index] = cloneMemory(revisions[index])
	}
	return values, nil
}

func (r *Repository) SaveMemory(ctx context.Context, value memory.Memory, expected uint64) (memory.Memory, error) {
	if value.ID == "" {
		value.ID = uuid.NewString()
	}
	if err := ctx.Err(); err != nil {
		return memory.Memory{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if expected == 0 && r.tombstones[memoryTombstoneKey(value.UserID, value.ID)] {
		return memory.Memory{}, memory.ErrRevisionConflict
	}
	if r.memories[value.UserID] == nil {
		r.memories[value.UserID] = map[string][]memory.Memory{}
	}
	revisions := r.memories[value.UserID][value.ID]
	if uint64(len(revisions)) != expected {
		return memory.Memory{}, memory.ErrRevisionConflict
	}
	value.Revision = expected + 1
	r.memories[value.UserID][value.ID] = append(revisions, cloneMemory(value))
	return cloneMemory(value), nil
}

func (r *Repository) DeleteMemory(ctx context.Context, userID, id string, expected uint64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	revisions := r.memories[userID][id]
	if len(revisions) == 0 {
		return memory.ErrNotFound
	}
	if uint64(len(revisions)) != expected {
		return memory.ErrRevisionConflict
	}
	delete(r.memories[userID], id)
	r.tombstones[memoryTombstoneKey(userID, id)] = true
	return nil
}

func (r *Repository) GetSettings(ctx context.Context, userID string) (memory.Settings, error) {
	if err := ctx.Err(); err != nil {
		return memory.Settings{}, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	value, exists := r.settings[userID]
	if !exists {
		return memory.Settings{UserID: userID}, memory.ErrNotFound
	}
	return value, nil
}

func (r *Repository) SaveSettings(ctx context.Context, value memory.Settings, expected uint64) (memory.Settings, error) {
	if err := ctx.Err(); err != nil {
		return memory.Settings{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	current, exists := r.settings[value.UserID]
	if (!exists && expected != 0) || (exists && current.Revision != expected) {
		return memory.Settings{}, memory.ErrRevisionConflict
	}
	value.Revision = expected + 1
	r.settings[value.UserID] = value
	return value, nil
}

func memoryTombstoneKey(userID, id string) string { return userID + "\x00" + id }

func (r *Repository) ListProfiles(ctx context.Context, userID string) ([]memory.AgentProfile, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return orderedHeads(r.profiles[userID], cloneProfile, func(v memory.AgentProfile) time.Time { return v.UpdatedAt }), nil
}

func (r *Repository) GetProfile(ctx context.Context, userID, id string) (memory.AgentProfile, error) {
	if err := ctx.Err(); err != nil {
		return memory.AgentProfile{}, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	revisions := r.profiles[userID][id]
	if len(revisions) == 0 {
		return memory.AgentProfile{}, memory.ErrNotFound
	}
	return cloneProfile(revisions[len(revisions)-1]), nil
}

func (r *Repository) SaveProfile(ctx context.Context, value memory.AgentProfile, expected uint64) (memory.AgentProfile, error) {
	value.Revision = expected + 1
	return saveTestVersion(ctx, &r.mu, r.profiles, value.UserID, value.ID, cloneProfile(value), expected)
}

func (r *Repository) CreateSnapshot(ctx context.Context, value memory.Snapshot) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.snapshots[value.ID]; exists {
		return memory.ErrRevisionConflict
	}
	r.snapshots[value.ID] = cloneSnapshot(value)
	return nil
}

func (r *Repository) GetSnapshot(ctx context.Context, userID, id string) (memory.Snapshot, error) {
	if err := ctx.Err(); err != nil {
		return memory.Snapshot{}, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	value, exists := r.snapshots[id]
	if !exists || value.UserID != userID {
		return memory.Snapshot{}, memory.ErrNotFound
	}
	return cloneSnapshot(value), nil
}

func (r *Repository) SaveRecallEvent(ctx context.Context, value memory.RecallEvent) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.recalls[value.ID]; exists {
		return memory.ErrRevisionConflict
	}
	r.recalls[value.ID] = cloneRecallEvent(value)
	return nil
}

func (r *Repository) GetRecallEvent(ctx context.Context, userID, id string) (memory.RecallEvent, error) {
	if err := ctx.Err(); err != nil {
		return memory.RecallEvent{}, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	value, exists := r.recalls[id]
	if !exists || value.UserID != userID {
		return memory.RecallEvent{}, memory.ErrNotFound
	}
	return cloneRecallEvent(value), nil
}

func (r *Repository) ListRecallEvents(ctx context.Context, userID string, limit uint) ([]memory.RecallEvent, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	values := []memory.RecallEvent{}
	for _, value := range r.recalls {
		if value.UserID == userID {
			values = append(values, cloneRecallEvent(value))
		}
	}
	sort.Slice(values, func(i, j int) bool { return values[i].CreatedAt.After(values[j].CreatedAt) })
	if len(values) > int(limit) {
		values = values[:limit]
	}
	return values, nil
}

func (r *Repository) ListRecallEventsPage(ctx context.Context, userID string, offset, limit uint) ([]memory.RecallEvent, int, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	if limit == 0 || limit > 100 {
		return nil, 0, memory.ErrInvalid
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	values := []memory.RecallEvent{}
	for _, value := range r.recalls {
		if value.UserID == userID {
			values = append(values, cloneRecallEvent(value))
		}
	}
	sort.Slice(values, func(i, j int) bool {
		if values[i].CreatedAt.Equal(values[j].CreatedAt) {
			return values[i].ID > values[j].ID
		}
		return values[i].CreatedAt.After(values[j].CreatedAt)
	})
	total := len(values)
	if offset >= uint(total) {
		return []memory.RecallEvent{}, total, nil
	}
	end := min(offset+limit, uint(total))
	return values[offset:end], total, nil
}

func cloneMemory(value memory.Memory) memory.Memory {
	if value.Provenance != nil {
		provenance := *value.Provenance
		provenance.EvidenceIDs = append([]string(nil), value.Provenance.EvidenceIDs...)
		value.Provenance = &provenance
	}
	return value
}

func cloneRecallEvent(value memory.RecallEvent) memory.RecallEvent {
	value.Selected = append([]memory.RecallItem{}, value.Selected...)
	return value
}
func cloneProfile(value memory.AgentProfile) memory.AgentProfile {
	value.LongTermGoals = append([]string{}, value.LongTermGoals...)
	return value
}
func cloneSnapshot(value memory.Snapshot) memory.Snapshot {
	value.Entries = append([]memory.SnapshotEntry{}, value.Entries...)
	if value.Profile != nil {
		copy := *value.Profile
		copy.LongTermGoals = append([]string{}, value.Profile.LongTermGoals...)
		value.Profile = &copy
	}
	return value
}

func (r *Repository) SearchMemories(ctx context.Context, user, query string, limit uint) ([]memory.Memory, error) {
	values, err := r.ListMemories(ctx, user)
	if uint(len(values)) > limit {
		values = values[:limit]
	}
	return values, err
}

func orderedHeads[T any](rows map[string][]T, clone func(T) T, updated func(T) time.Time) []T {
	values := []T{}
	for _, versions := range rows {
		values = append(values, clone(versions[len(versions)-1]))
	}
	sort.Slice(values, func(i, j int) bool { return updated(values[i]).After(updated(values[j])) })
	return values
}
func appendVersion[T any](rows map[string]map[string][]T, user, id string, value T, expected uint64) error {
	if rows[user] == nil {
		rows[user] = map[string][]T{}
	}
	versions := rows[user][id]
	if uint64(len(versions)) != expected {
		return memory.ErrRevisionConflict
	}
	rows[user][id] = append(versions, value)
	return nil
}

func saveTestVersion[T any](ctx context.Context, mu *sync.RWMutex, rows map[string]map[string][]T, user, id string, value T, expected uint64) (T, error) {
	if err := ctx.Err(); err != nil {
		var empty T
		return empty, err
	}
	mu.Lock()
	defer mu.Unlock()
	if err := appendVersion(rows, user, id, value, expected); err != nil {
		var empty T
		return empty, err
	}
	return value, nil
}
