package chattest

import (
	"context"
	"sort"
	"sync"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
)

type MemoryAuthorizationWaitStore struct {
	Mu      sync.Mutex
	records map[string]workspaceagent.AuthorizationWaitRecord
	now     func() time.Time
}

func NewMemoryAuthorizationWaitStore() *MemoryAuthorizationWaitStore {
	return &MemoryAuthorizationWaitStore{
		records: map[string]workspaceagent.AuthorizationWaitRecord{},
		now:     func() time.Time { return time.Now().UTC() },
	}
}

func sameAuthorizationWaitIdentity(a, b workspaceagent.AuthorizationWaitRecord) bool {
	return a.UserID == b.UserID && a.WorkspaceID == b.WorkspaceID && a.ConversationID == b.ConversationID &&
		a.TurnID == b.TurnID && a.ConnectorKind == b.ConnectorKind && a.ConnectorID == b.ConnectorID && a.Provider == b.Provider
}

func isStalePendingWait(existing, incoming workspaceagent.AuthorizationWaitRecord) bool {
	return existing.UserID == incoming.UserID && existing.WorkspaceID == incoming.WorkspaceID &&
		existing.ConversationID == incoming.ConversationID && existing.ConnectorKind == incoming.ConnectorKind &&
		existing.TurnID != incoming.TurnID && existing.State == workspaceagent.AuthorizationWaitStatePending
}

func (s *MemoryAuthorizationWaitStore) RecordPending(_ context.Context, record workspaceagent.AuthorizationWaitRecord) (workspaceagent.AuthorizationWaitRecord, error) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	normalized, err := workspaceagent.NormalizeWaitRecordForInsert(record, s.now().UTC())
	if err != nil {
		return workspaceagent.AuthorizationWaitRecord{}, err
	}
	now := s.now().UTC()
	for _, existing := range s.records {
		if sameAuthorizationWaitIdentity(existing, normalized) {
			return existing, nil
		}
	}
	for id, existing := range s.records {
		if !isStalePendingWait(existing, normalized) {
			continue
		}
		existing.State = workspaceagent.AuthorizationWaitStateCancelled
		existing.Revision++
		existing.UpdatedAt = now
		s.records[id] = existing
	}
	s.records[normalized.WaitID] = normalized
	return normalized, nil
}

func (s *MemoryAuthorizationWaitStore) MatchAndAuthorize(_ context.Context, grant workspaceagent.ConnectorAuthorizationGrant) ([]workspaceagent.AuthorizationWaitRecord, error) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	now := s.now().UTC()
	normalized, err := workspaceagent.NormalizeGrant(grant, now)
	if err != nil {
		return nil, err
	}
	var matched []workspaceagent.AuthorizationWaitRecord
	for id, row := range s.records {
		if row.State == workspaceagent.AuthorizationWaitStatePending && !row.ExpiresAt.After(now) {
			row.State, row.Revision, row.UpdatedAt = workspaceagent.AuthorizationWaitStateExpired, row.Revision+1, now
			s.records[id] = row
			continue
		}
		if !workspaceagent.GrantMatchesWait(row, normalized, now) {
			continue
		}
		at := normalized.GrantedAt
		row.State, row.CredentialRevisionAfter, row.Revision, row.UpdatedAt, row.AuthorizedAt = workspaceagent.AuthorizationWaitStateAuthorized, workspaceagent.ClampRevisionInt64(normalized.CredentialRevision), row.Revision+1, now, &at
		s.records[id] = row
		matched = append(matched, row)
	}
	sort.Slice(matched, func(i, j int) bool { return matched[i].CreatedAt.Before(matched[j].CreatedAt) })
	return matched, nil
}

func (s *MemoryAuthorizationWaitStore) ListByConversation(_ context.Context, userID, workspaceID, conversationID string) ([]workspaceagent.AuthorizationWaitRecord, error) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	var items []workspaceagent.AuthorizationWaitRecord
	for _, row := range s.records {
		if row.UserID == userID && row.WorkspaceID == workspaceID && row.ConversationID == conversationID {
			items = append(items, row)
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].CreatedAt.Before(items[j].CreatedAt) })
	return items, nil
}

func (s *MemoryAuthorizationWaitStore) CancelByTurn(_ context.Context, userID, workspaceID, conversationID, turnID string) error {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	s.cancelMatching(userID, workspaceID, conversationID, turnID)
	return nil
}

func (s *MemoryAuthorizationWaitStore) CancelByConversation(_ context.Context, userID, workspaceID, conversationID string) error {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	s.cancelMatching(userID, workspaceID, conversationID, "")
	return nil
}

func (s *MemoryAuthorizationWaitStore) cancelMatching(userID, workspaceID, conversationID, turnID string) {
	now := s.now().UTC()
	for id, row := range s.records {
		if row.UserID != userID || row.WorkspaceID != workspaceID || row.ConversationID != conversationID || row.State != workspaceagent.AuthorizationWaitStatePending {
			continue
		}
		if turnID != "" && row.TurnID != turnID {
			continue
		}
		row.State, row.Revision, row.UpdatedAt = workspaceagent.AuthorizationWaitStateCancelled, row.Revision+1, now
		s.records[id] = row
	}
}

func (s *MemoryAuthorizationWaitStore) CancelWait(_ context.Context, waitID string, expectedRevision int64) error {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	row, ok := s.records[waitID]
	if !ok {
		return workspaceagent.ErrNotFound
	}
	if row.Revision != expectedRevision {
		return workspaceagent.ErrConflict
	}
	row.State, row.Revision, row.UpdatedAt = workspaceagent.AuthorizationWaitStateCancelled, row.Revision+1, s.now().UTC()
	s.records[waitID] = row
	return nil
}

func (s *MemoryAuthorizationWaitStore) SetContinuationTurn(_ context.Context, waitID string, expectedRevision int64, turnID string) error {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	row, ok := s.records[waitID]
	if !ok {
		return workspaceagent.ErrNotFound
	}
	if row.Revision != expectedRevision {
		return workspaceagent.ErrConflict
	}
	row.ContinuationTurnID, row.Revision, row.UpdatedAt = turnID, row.Revision+1, s.now().UTC()
	s.records[waitID] = row
	return nil
}

func (s *MemoryAuthorizationWaitStore) SetNowForTest(fn func() time.Time) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	s.now = fn
}

var _ workspaceagent.AuthorizationWaitStore = (*MemoryAuthorizationWaitStore)(nil)
