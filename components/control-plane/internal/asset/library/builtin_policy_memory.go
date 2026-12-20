package assetlibrary

import (
	"context"
	"slices"
	"sync"
)

// MemoryBuiltinMCPPolicyStore 用于无数据库装配和测试；锁内同时提交策略及审计。
type MemoryBuiltinMCPPolicyStore struct {
	mu       sync.RWMutex
	policies map[string]BuiltinMCPPolicy
	audit    []BuiltinMCPPolicy
}

func NewMemoryBuiltinMCPPolicyStore() *MemoryBuiltinMCPPolicyStore {
	return &MemoryBuiltinMCPPolicyStore{policies: map[string]BuiltinMCPPolicy{}}
}

func (s *MemoryBuiltinMCPPolicyStore) GetBuiltinMCPPolicy(ctx context.Context, id string) (BuiltinMCPPolicy, error) {
	if err := ctx.Err(); err != nil {
		return BuiltinMCPPolicy{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	policy, exists := s.policies[id]
	if !exists {
		return BuiltinMCPPolicy{}, ErrNotFound
	}
	policy.AllowedTools = slices.Clone(policy.AllowedTools)
	return policy, nil
}

func (s *MemoryBuiltinMCPPolicyStore) SaveBuiltinMCPPolicy(ctx context.Context, policy BuiltinMCPPolicy, expected uint64) (BuiltinMCPPolicy, error) {
	if err := ctx.Err(); err != nil {
		return BuiltinMCPPolicy{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.policies[policy.AssetID].Revision != expected || policy.Revision != expected+1 {
		return BuiltinMCPPolicy{}, ErrRevisionConflict
	}
	policy.AllowedTools = slices.Clone(policy.AllowedTools)
	s.policies[policy.AssetID] = policy
	s.audit = append(s.audit, policy)
	policy.AllowedTools = slices.Clone(policy.AllowedTools)
	return policy, nil
}
