// Package recordstest 提供业务记录的内存替身；生产使用 PostgreSQL records.Store。
package recordstest

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"sync"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
)

type Config struct {
	Root string
	Now  func() time.Time
}
type state struct {
	mu       sync.Mutex
	purged   map[string]bool
	rows     map[string]api.ProjectMemory
	receipts map[string]receipt
}
type receipt struct {
	command string
	value   api.ProjectMemory
}
type Store struct {
	state *state
	now   func() time.Time
}

var registry = struct {
	sync.Mutex
	states map[string]*state
}{states: map[string]*state{}}

func New(config Config) (*Store, error) {
	registry.Lock()
	defer registry.Unlock()
	shared := registry.states[config.Root]
	if shared == nil || config.Root == "" {
		shared = &state{rows: map[string]api.ProjectMemory{}, receipts: map[string]receipt{}, purged: map[string]bool{}}
		registry.states[config.Root] = shared
	}
	now := config.Now
	if now == nil {
		now = time.Now
	}
	return &Store{state: shared, now: now}, nil
}
func slot(scope projectmemory.Scope, id string) string {
	raw, _ := json.Marshal([]any{scope, id})
	return string(raw)
}
func (s *Store) Get(ctx context.Context, scope projectmemory.Scope, id string) (api.ProjectMemory, error) {
	if err := ctx.Err(); err != nil {
		return api.ProjectMemory{}, err
	}
	s.state.mu.Lock()
	defer s.state.mu.Unlock()
	value, ok := s.state.rows[slot(scope, id)]
	if !ok {
		return value, projectmemory.ErrNotFound
	}
	return value, nil
}
func (s *Store) ListProjectMemories(ctx context.Context, scope projectmemory.Scope, disabled bool) ([]api.ProjectMemory, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.state.mu.Lock()
	defer s.state.mu.Unlock()
	if s.state.purged[slot(scope, "")] {
		return nil, projectmemory.ErrNotFound
	}
	out := []api.ProjectMemory{}
	for key, value := range s.state.rows {
		if key == slot(scope, value.ID) && value.DeletedAt == nil && (disabled || !value.Disabled) {
			out = append(out, value)
		}
	}
	return out, nil
}
func (s *Store) ApplyProjectMemory(ctx context.Context, c projectmemory.Command) (api.ProjectMemory, error) {
	if err := ctx.Err(); err != nil {
		return api.ProjectMemory{}, err
	}
	s.state.mu.Lock()
	defer s.state.mu.Unlock()
	if s.state.purged[slot(c.Scope, "")] {
		return api.ProjectMemory{}, projectmemory.ErrNotFound
	}
	raw, _ := json.Marshal(c)
	command := string(raw)
	key := slot(c.Scope, c.IdempotencyKey)
	if r, ok := s.state.receipts[key]; ok {
		if r.command != command {
			return api.ProjectMemory{}, projectmemory.ErrConflict
		}
		return r.value, nil
	}
	old, err := s.currentForUpdate(c)
	if err != nil {
		return api.ProjectMemory{}, err
	}

	value := c.Memory
	value.ProjectID = c.Scope.ProjectID
	value.Revision = old.Revision + 1
	value.UpdatedAt = s.now()
	value.CreatedAt = old.CreatedAt
	if value.CreatedAt.IsZero() {
		value.CreatedAt = value.UpdatedAt
	}
	if c.Operation == "project.memory.delete" {
		value.DeletedAt = &value.UpdatedAt
	}
	s.state.rows[slot(c.Scope, value.ID)] = value
	s.state.receipts[key] = receipt{command, value}
	return value, nil
}

func (s *Store) Recall(ctx context.Context, scope projectmemory.Scope, query string, limit int) ([]api.ProjectMemory, error) {
	values, err := s.ListProjectMemories(ctx, scope, false)
	filtered := values[:0]
	for _, value := range values {
		if strings.Contains(strings.ToLower(value.Title+"\n"+value.Content), strings.ToLower(query)) {
			filtered = append(filtered, value)
		}
	}
	sort.Slice(filtered, func(i, j int) bool { return filtered[i].ID < filtered[j].ID })
	values = filtered
	if len(values) > limit {
		values = values[:limit]
	}
	return values, err
}

func (s *Store) PageProjectMemories(ctx context.Context, scope projectmemory.Scope, query projectmemory.PageQuery) (projectmemory.Page, error) {
	query, err := query.Normalize()
	if err != nil {
		return projectmemory.Page{}, err
	}
	values, err := s.ListProjectMemories(ctx, scope, true)
	if err != nil {
		return projectmemory.Page{}, err
	}
	sort.Slice(values, func(i, j int) bool { return values[i].ID < values[j].ID })
	items := []api.ProjectMemory{}
	for _, value := range values {
		if value.ID <= query.Cursor || !query.Matches(value.ID, value.Title, value.Content, value.Disabled) {
			continue
		}
		items = append(items, value)
		if len(items) >= query.Size {
			break
		}
	}
	return projectmemory.Page{Items: items}, nil
}

func (s *Store) PurgeProjectMemories(ctx context.Context, scope projectmemory.Scope, _ string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.state.mu.Lock()
	defer s.state.mu.Unlock()
	for key, value := range s.state.rows {
		if key == slot(scope, value.ID) {
			delete(s.state.rows, key)
		}
	}
	s.state.purged[slot(scope, "")] = true
	return nil
}

func (s *Store) currentForUpdate(c projectmemory.Command) (api.ProjectMemory, error) {
	old, found := s.state.rows[slot(c.Scope, c.Memory.ID)]
	if !found && c.ExpectedRevision != 0 {
		return old, projectmemory.ErrNotFound
	}
	if old.Revision != c.ExpectedRevision || old.DeletedAt != nil {
		return old, projectmemory.ErrConflict
	}
	return old, nil
}
