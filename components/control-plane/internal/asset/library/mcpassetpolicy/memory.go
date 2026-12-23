package mcpassetpolicy

import (
	"context"
	"sync"
)

// MemoryStore 用于无数据库装配和测试；锁内同时提交策略及审计。
type MemoryStore struct {
	mu       sync.RWMutex
	policies map[string]Policy
	audit    []Policy
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{policies: map[string]Policy{}}
}

func (s *MemoryStore) GetMCPAssetPolicy(ctx context.Context, id string) (Policy, error) {
	if err := ctx.Err(); err != nil {
		return Policy{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	policy, exists := s.policies[id]
	if !exists {
		return Policy{}, ErrNotFound
	}
	policy.ToolPolicies = CloneToolPolicies(policy.ToolPolicies)
	return policy, nil
}

func (s *MemoryStore) SaveMCPAssetPolicy(ctx context.Context, policy Policy, expected uint64) (Policy, error) {
	if err := ctx.Err(); err != nil {
		return Policy{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.policies[policy.AssetID].Revision != expected || policy.Revision != expected+1 {
		return Policy{}, ErrRevisionConflict
	}
	stored := policy
	stored.ToolPolicies = CloneToolPolicies(policy.ToolPolicies)
	s.policies[policy.AssetID] = stored
	s.audit = append(s.audit, stored)
	out := stored
	out.ToolPolicies = CloneToolPolicies(stored.ToolPolicies)
	return out, nil
}
