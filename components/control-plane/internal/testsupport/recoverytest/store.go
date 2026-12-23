// Package recoverytest 为恢复用例提供显式内存替身；生产装配必须使用持久仓库。
package recoverytest

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/recovery"
	"github.com/google/uuid"
)

type Store struct {
	mu       sync.Mutex
	commands map[recovery.Key]recovery.Command
	expiry   map[recovery.Key]time.Time
}

func New() *Store {
	return &Store{commands: map[recovery.Key]recovery.Command{}, expiry: map[recovery.Key]time.Time{}}
}
func (s *Store) Accept(_ context.Context, c recovery.Command) (recovery.Command, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c.Fingerprint = recovery.Fingerprint(c.ActorID, c.Payload)
	if old, ok := s.commands[c.Key]; ok {
		if old.Fingerprint != c.Fingerprint {
			return old, recovery.ErrConflict
		}
		return old, nil
	}
	for _, old := range s.commands {
		if old.WorkspaceID == c.WorkspaceID && old.Kind == c.Kind && old.RunID == c.RunID && old.Status == "pending" {
			return recovery.Command{}, recovery.ErrConflict
		}
	}
	c.Status = "pending"
	s.commands[c.Key] = c
	return c, nil
}
func (s *Store) Get(_ context.Context, k recovery.Key) (recovery.Command, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.commands[k]
	if !ok {
		return c, recovery.ErrNotFound
	}
	return c, nil
}
func (s *Store) Pending(_ context.Context, kind string, limit int) ([]recovery.Command, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []recovery.Command
	for k, c := range s.commands {
		if c.Kind == kind && c.Status == "pending" && time.Now().After(s.expiry[k]) {
			out = append(out, c)
			if len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}
func (s *Store) Claim(_ context.Context, k recovery.Key, ttl time.Duration) (recovery.Command, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.commands[k]
	if !ok {
		return c, recovery.ErrNotFound
	}
	if c.Status != "pending" {
		return c, nil
	}
	if time.Now().Before(s.expiry[k]) {
		return c, recovery.ErrPending
	}
	c.LeaseToken = uuid.NewString()
	s.commands[k] = c
	s.expiry[k] = time.Now().Add(ttl)
	return c, nil
}
func (s *Store) Complete(_ context.Context, c recovery.Command, receipt json.RawMessage, failure string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, ok := s.commands[c.Key]
	if !ok || old.LeaseToken != c.LeaseToken || old.Status != "pending" || time.Now().After(s.expiry[c.Key]) {
		return recovery.ErrLeaseLost
	}
	old.Status = "applied"
	if failure != "" {
		old.Status = "rejected"
	}
	old.Receipt, old.Failure = receipt, failure
	old.LeaseToken = ""
	s.commands[c.Key] = old
	delete(s.expiry, c.Key)
	return nil
}
func (s *Store) Retry(_ context.Context, c recovery.Command) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, ok := s.commands[c.Key]
	if !ok || old.LeaseToken != c.LeaseToken || old.Status != "pending" || time.Now().After(s.expiry[c.Key]) {
		return recovery.ErrLeaseLost
	}
	old.LeaseToken = ""
	s.commands[c.Key] = old
	delete(s.expiry, c.Key)
	return nil
}

func (s *Store) Active(_ context.Context, k recovery.Key) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.commands {
		if c.WorkspaceID == k.WorkspaceID && c.Kind == k.Kind && c.RunID == k.RunID && c.Status == "pending" {
			return true, nil
		}
	}
	return false, nil
}
