package assetlibrary

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"
)

// MemoryAgentRoleTagStore 在内存测试与无数据库装配场景下维护角色标签目录。
type MemoryAgentRoleTagStore struct {
	mu   sync.RWMutex
	tags map[string]AgentRoleTag
}

// NewMemoryAgentRoleTagStore 创建已预置四个默认核心角色的内存标签存储。
func NewMemoryAgentRoleTagStore() *MemoryAgentRoleTagStore {
	epoch := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	defaults := []AgentRoleTag{
		{ID: "architect", Label: "架构师", Builtin: true, SortOrder: 10, Revision: 1, UpdatedBy: "system", CreatedAt: epoch, UpdatedAt: epoch},
		{ID: "developer", Label: "开发工程师", Builtin: true, SortOrder: 20, Revision: 1, UpdatedBy: "system", CreatedAt: epoch, UpdatedAt: epoch},
		{ID: "reviewer", Label: "代码审查员", Builtin: true, SortOrder: 30, Revision: 1, UpdatedBy: "system", CreatedAt: epoch, UpdatedAt: epoch},
		{ID: "tester", Label: "测试工程师", Builtin: true, SortOrder: 40, Revision: 1, UpdatedBy: "system", CreatedAt: epoch, UpdatedAt: epoch},
	}
	tags := make(map[string]AgentRoleTag, len(defaults))
	for _, item := range defaults {
		tags[item.ID] = item
	}
	return &MemoryAgentRoleTagStore{tags: tags}
}

func (s *MemoryAgentRoleTagStore) ListAgentRoleTags(ctx context.Context) ([]AgentRoleTag, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	items := make([]AgentRoleTag, 0, len(s.tags))
	for _, item := range s.tags {
		items = append(items, item)
	}
	sortAgentRoleTags(items)
	return items, nil
}

func (s *MemoryAgentRoleTagStore) CreateAgentRoleTag(ctx context.Context, tag AgentRoleTag) (AgentRoleTag, error) {
	if err := ctx.Err(); err != nil {
		return AgentRoleTag{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.tags[tag.ID]; exists {
		return AgentRoleTag{}, ErrNameExists
	}
	maxOrder := 0
	for _, item := range s.tags {
		if strings.EqualFold(strings.TrimSpace(item.Label), tag.Label) {
			return AgentRoleTag{}, ErrNameExists
		}
		if item.SortOrder > maxOrder {
			maxOrder = item.SortOrder
		}
	}
	tag.SortOrder = maxOrder + 10
	s.tags[tag.ID] = tag
	return tag, nil
}

func (s *MemoryAgentRoleTagStore) SaveAgentRoleTag(ctx context.Context, id, label string, expectedRevision uint64, updatedBy string, updatedAt time.Time) (AgentRoleTag, error) {
	if err := ctx.Err(); err != nil {
		return AgentRoleTag{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, exists := s.tags[id]
	if !exists {
		return AgentRoleTag{}, ErrNotFound
	}
	if current.Revision != expectedRevision {
		return AgentRoleTag{}, ErrRevisionConflict
	}
	for _, item := range s.tags {
		if item.ID != id && strings.EqualFold(strings.TrimSpace(item.Label), label) {
			return AgentRoleTag{}, ErrNameExists
		}
	}
	current.Label = label
	if current.Builtin {
		current.Customized = true
	}
	current.Revision = expectedRevision + 1
	current.UpdatedBy = updatedBy
	current.UpdatedAt = updatedAt
	s.tags[id] = current
	return current, nil
}

func (s *MemoryAgentRoleTagStore) DeleteAgentRoleTag(ctx context.Context, id string, expectedRevision uint64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, exists := s.tags[id]
	if !exists {
		return ErrNotFound
	}
	if expectedRevision > 0 && current.Revision != expectedRevision {
		return ErrRevisionConflict
	}
	delete(s.tags, id)
	return nil
}

func sortAgentRoleTags(items []AgentRoleTag) {
	sort.Slice(items, func(i, j int) bool {
		if items[i].SortOrder != items[j].SortOrder {
			return items[i].SortOrder < items[j].SortOrder
		}
		if !items[i].CreatedAt.Equal(items[j].CreatedAt) {
			return items[i].CreatedAt.Before(items[j].CreatedAt)
		}
		return items[i].ID < items[j].ID
	})
}
