package trackerconnectortest

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	trackerconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/tracker"
)

type MemoryRepository struct {
	connectors        map[string]trackerconnector.Connector
	credentials       map[string]map[string][]trackerconnector.EncryptedCredential
	oauthConfigs      map[string]trackerconnector.OAuthConfigRecord
	oauthTransactions map[string]trackerconnector.OAuthTransactionRecord
	oauthGrants       map[string]trackerconnector.OAuthGrantRecord
	mu                sync.RWMutex
}

func NewMemoryRepository() *MemoryRepository {
	return &MemoryRepository{
		connectors:        make(map[string]trackerconnector.Connector),
		credentials:       make(map[string]map[string][]trackerconnector.EncryptedCredential),
		oauthConfigs:      make(map[string]trackerconnector.OAuthConfigRecord),
		oauthTransactions: make(map[string]trackerconnector.OAuthTransactionRecord),
		oauthGrants:       make(map[string]trackerconnector.OAuthGrantRecord),
	}
}

func (r *MemoryRepository) ListConnectors(context.Context) ([]trackerconnector.Connector, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	values := make([]trackerconnector.Connector, 0, len(r.connectors))
	for _, value := range r.connectors {
		values = append(values, value)
	}
	slices.SortFunc(values, func(a, b trackerconnector.Connector) int { return strings.Compare(a.ID, b.ID) })
	return values, nil
}

func (r *MemoryRepository) GetConnector(_ context.Context, id string) (trackerconnector.Connector, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	value, ok := r.connectors[id]
	if !ok {
		return trackerconnector.Connector{}, trackerconnector.ErrNotFound
	}
	return value, nil
}

func (r *MemoryRepository) SaveConnector(_ context.Context, value trackerconnector.Connector, expected uint64) (trackerconnector.Connector, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	current, exists := r.connectors[value.ID]
	if !exists && expected != 0 || exists && current.Revision != expected {
		return trackerconnector.Connector{}, trackerconnector.ErrRevisionConflict
	}
	value.Revision = expected + 1
	r.connectors[value.ID] = value
	return value, nil
}

func (r *MemoryRepository) ListCredentials(_ context.Context, userID string) ([]trackerconnector.EncryptedCredential, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	values := []trackerconnector.EncryptedCredential{}
	for _, revisions := range r.credentials[userID] {
		if len(revisions) > 0 {
			values = append(values, revisions[len(revisions)-1])
		}
	}
	return values, nil
}

func (r *MemoryRepository) GetCredential(_ context.Context, userID, connectorID string, revision uint64) (trackerconnector.EncryptedCredential, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	revisions := r.credentials[userID][connectorID]
	if len(revisions) == 0 || !revisions[len(revisions)-1].Configured {
		return trackerconnector.EncryptedCredential{}, trackerconnector.ErrNotFound
	}
	if revision == 0 {
		return revisions[len(revisions)-1], nil
	}
	for _, value := range revisions {
		if value.Revision > revision && !value.Configured {
			return trackerconnector.EncryptedCredential{}, trackerconnector.ErrNotFound
		}
	}
	for _, value := range revisions {
		if value.Revision == revision {
			return value, nil
		}
	}
	return trackerconnector.EncryptedCredential{}, trackerconnector.ErrNotFound
}

func (r *MemoryRepository) SaveCredential(_ context.Context, value trackerconnector.EncryptedCredential, expected uint64) (trackerconnector.EncryptedCredential, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.credentials[value.UserID] == nil {
		r.credentials[value.UserID] = make(map[string][]trackerconnector.EncryptedCredential)
	}
	revisions := r.credentials[value.UserID][value.ConnectorID]
	current := uint64(0)
	if len(revisions) > 0 {
		current = revisions[len(revisions)-1].Revision
	}
	if current != expected {
		return trackerconnector.EncryptedCredential{}, trackerconnector.ErrRevisionConflict
	}
	value.Revision = expected + 1
	r.credentials[value.UserID][value.ConnectorID] = append(revisions, value)
	return value, nil
}

func (r *MemoryRepository) DeleteCredential(_ context.Context, userID, connectorID string, expected uint64, now time.Time) (trackerconnector.EncryptedCredential, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	revisions := r.credentials[userID][connectorID]
	if len(revisions) == 0 {
		return trackerconnector.EncryptedCredential{}, trackerconnector.ErrNotFound
	}
	if revisions[len(revisions)-1].Revision != expected {
		return trackerconnector.EncryptedCredential{}, trackerconnector.ErrRevisionConflict
	}
	value := trackerconnector.EncryptedCredential{UserID: userID, ConnectorID: connectorID, Configured: false, Revision: expected + 1, UpdatedAt: now}
	r.credentials[userID][connectorID] = append(revisions, value)
	return value, nil
}

func (r *MemoryRepository) SaveOAuthConfig(_ context.Context, value trackerconnector.OAuthConfigRecord, expected uint64) (trackerconnector.OAuthConfigRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	current, exists := r.oauthConfigs[value.ConnectorID]
	if !exists && expected != 0 || exists && current.Revision != expected {
		return trackerconnector.OAuthConfigRecord{}, trackerconnector.ErrRevisionConflict
	}
	value.Revision = expected + 1
	r.oauthConfigs[value.ConnectorID] = value
	return value, nil
}

func (r *MemoryRepository) GetOAuthConfig(_ context.Context, connectorID string) (trackerconnector.OAuthConfigRecord, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	value, ok := r.oauthConfigs[connectorID]
	if !ok {
		return trackerconnector.OAuthConfigRecord{}, trackerconnector.ErrNotFound
	}
	return value, nil
}

func (r *MemoryRepository) SaveOAuthTransaction(_ context.Context, value trackerconnector.OAuthTransactionRecord) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for stateHash, transaction := range r.oauthTransactions {
		if transaction.ExpiresAt.Before(value.CreatedAt) {
			delete(r.oauthTransactions, stateHash)
		}
	}
	if _, exists := r.oauthTransactions[value.StateHash]; exists {
		return trackerconnector.ErrRevisionConflict
	}
	r.oauthTransactions[value.StateHash] = value
	return nil
}

func (r *MemoryRepository) TakeOAuthTransaction(_ context.Context, stateHash string) (trackerconnector.OAuthTransactionRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	value, ok := r.oauthTransactions[stateHash]
	if !ok {
		return trackerconnector.OAuthTransactionRecord{}, trackerconnector.ErrNotFound
	}
	delete(r.oauthTransactions, stateHash)
	return value, nil
}

func (r *MemoryRepository) OAuthTransaction(stateHash string) (trackerconnector.OAuthTransactionRecord, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	value, ok := r.oauthTransactions[stateHash]
	return value, ok
}

func oauthGrantKey(connectorID, userID, workspaceID string) string {
	return connectorID + "\x00" + userID + "\x00" + workspaceID
}

func (r *MemoryRepository) ListOAuthGrants(_ context.Context, userID string) ([]trackerconnector.OAuthGrantRecord, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	values := []trackerconnector.OAuthGrantRecord{}
	for _, value := range r.oauthGrants {
		if value.UserID == userID {
			values = append(values, value)
		}
	}
	slices.SortFunc(values, func(a, b trackerconnector.OAuthGrantRecord) int {
		if a.ConnectorID != b.ConnectorID {
			return strings.Compare(a.ConnectorID, b.ConnectorID)
		}
		return strings.Compare(a.WorkspaceID, b.WorkspaceID)
	})
	return values, nil
}

func (r *MemoryRepository) GetOAuthGrant(_ context.Context, connectorID, userID, workspaceID string) (trackerconnector.OAuthGrantRecord, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	value, ok := r.oauthGrants[oauthGrantKey(connectorID, userID, workspaceID)]
	if !ok {
		return trackerconnector.OAuthGrantRecord{}, trackerconnector.ErrNotFound
	}
	return value, nil
}

func (r *MemoryRepository) SaveOAuthGrant(_ context.Context, value trackerconnector.OAuthGrantRecord, expected uint64) (trackerconnector.OAuthGrantRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := oauthGrantKey(value.ConnectorID, value.UserID, value.WorkspaceID)
	current, exists := r.oauthGrants[key]
	if !exists && expected != 0 || exists && current.Revision != expected {
		return trackerconnector.OAuthGrantRecord{}, trackerconnector.ErrRevisionConflict
	}
	value.Revision = expected + 1
	r.oauthGrants[key] = value
	return value, nil
}

func (r *MemoryRepository) DeleteOAuthGrant(_ context.Context, connectorID, userID, workspaceID string, expected uint64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := oauthGrantKey(connectorID, userID, workspaceID)
	current, ok := r.oauthGrants[key]
	if !ok {
		return trackerconnector.ErrNotFound
	}
	if current.Revision != expected {
		return trackerconnector.ErrRevisionConflict
	}
	delete(r.oauthGrants, key)
	return nil
}
