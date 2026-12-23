package gitconnectortest

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
)

type MemoryRepository struct {
	workspaceCredentials map[string][]gitconnector.EncryptedWorkspaceCredential
	mu                   sync.RWMutex
	oauthConfigs         map[string]gitconnector.OAuthConfigRecord
	oauthTransactions    map[string]gitconnector.OAuthTransactionRecord
	connectors           map[string]gitconnector.Connector
	credentials          map[string]map[string][]gitconnector.EncryptedCredential
}

func NewMemoryRepository() *MemoryRepository {
	return &MemoryRepository{
		oauthConfigs:         make(map[string]gitconnector.OAuthConfigRecord),
		oauthTransactions:    make(map[string]gitconnector.OAuthTransactionRecord),
		workspaceCredentials: make(map[string][]gitconnector.EncryptedWorkspaceCredential),
		connectors:           make(map[string]gitconnector.Connector),
		credentials:          make(map[string]map[string][]gitconnector.EncryptedCredential),
	}
}

func (r *MemoryRepository) ListConnectors(context.Context) ([]gitconnector.Connector, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	values := make([]gitconnector.Connector, 0, len(r.connectors))
	for _, value := range r.connectors {
		values = append(values, value)
	}
	slices.SortFunc(values, func(a, b gitconnector.Connector) int { return strings.Compare(a.ID, b.ID) })
	return values, nil
}

func (r *MemoryRepository) GetConnector(_ context.Context, id string) (gitconnector.Connector, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	value, ok := r.connectors[id]
	if !ok {
		return gitconnector.Connector{}, gitconnector.ErrNotFound
	}
	return value, nil
}

func (r *MemoryRepository) SaveConnector(_ context.Context, value gitconnector.Connector, expected uint64) (gitconnector.Connector, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	current, exists := r.connectors[value.ID]
	if !exists && expected != 0 || exists && current.Revision != expected {
		return gitconnector.Connector{}, gitconnector.ErrRevisionConflict
	}
	value.Revision = expected + 1
	r.connectors[value.ID] = value
	return value, nil
}

func (r *MemoryRepository) ListCredentials(_ context.Context, userID string) ([]gitconnector.EncryptedCredential, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	values := []gitconnector.EncryptedCredential{}
	for _, revisions := range r.credentials[userID] {
		if len(revisions) > 0 {
			values = append(values, revisions[len(revisions)-1])
		}
	}
	return values, nil
}

func (r *MemoryRepository) GetCredential(_ context.Context, userID, connectorID string, revision uint64) (gitconnector.EncryptedCredential, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	revisions := r.credentials[userID][connectorID]
	if len(revisions) == 0 || !revisions[len(revisions)-1].Configured {
		return gitconnector.EncryptedCredential{}, gitconnector.ErrNotFound
	}
	if revision == 0 {
		return revisions[len(revisions)-1], nil
	}
	for _, value := range revisions {
		if value.Revision > revision && !value.Configured {
			return gitconnector.EncryptedCredential{}, gitconnector.ErrNotFound
		}
	}
	for _, value := range revisions {
		if value.Revision == revision {
			return value, nil
		}
	}
	return gitconnector.EncryptedCredential{}, gitconnector.ErrNotFound
}

func (r *MemoryRepository) SaveCredential(_ context.Context, value gitconnector.EncryptedCredential, expected uint64) (gitconnector.EncryptedCredential, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.credentials[value.UserID] == nil {
		r.credentials[value.UserID] = make(map[string][]gitconnector.EncryptedCredential)
	}
	revisions := r.credentials[value.UserID][value.ConnectorID]
	current := uint64(0)
	if len(revisions) > 0 {
		current = revisions[len(revisions)-1].Revision
	}
	if current != expected {
		return gitconnector.EncryptedCredential{}, gitconnector.ErrRevisionConflict
	}
	value.Revision = expected + 1
	r.credentials[value.UserID][value.ConnectorID] = append(revisions, value)
	return value, nil
}

func (r *MemoryRepository) DeleteCredential(_ context.Context, userID, connectorID string, expected uint64, now time.Time) (gitconnector.EncryptedCredential, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	revisions := r.credentials[userID][connectorID]
	if len(revisions) == 0 {
		return gitconnector.EncryptedCredential{}, gitconnector.ErrNotFound
	}
	if revisions[len(revisions)-1].Revision != expected {
		return gitconnector.EncryptedCredential{}, gitconnector.ErrRevisionConflict
	}
	value := gitconnector.EncryptedCredential{UserID: userID, ConnectorID: connectorID, Configured: false, Revision: expected + 1, UpdatedAt: now}
	r.credentials[userID][connectorID] = append(revisions, value)
	return value, nil
}

func (r *MemoryRepository) GetWorkspaceCredential(_ context.Context, workspaceID, connectorID string, revision uint64) (gitconnector.EncryptedWorkspaceCredential, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	versions := r.workspaceCredentials[workspaceID+"\x00"+connectorID]
	if len(versions) == 0 {
		return gitconnector.EncryptedWorkspaceCredential{}, gitconnector.ErrNotFound
	}
	head := versions[len(versions)-1]
	if revision == 0 {
		return head, nil
	}
	for _, value := range versions {
		if value.Revision > revision && !value.Configured {
			return gitconnector.EncryptedWorkspaceCredential{}, gitconnector.ErrNotFound
		}
	}
	if head.Configured {
		for _, value := range versions {
			if value.Revision == revision {
				return value, nil
			}
		}
	}
	return gitconnector.EncryptedWorkspaceCredential{}, gitconnector.ErrNotFound
}

func (r *MemoryRepository) SaveWorkspaceCredential(_ context.Context, value gitconnector.EncryptedWorkspaceCredential, expected uint64) (gitconnector.EncryptedWorkspaceCredential, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := value.WorkspaceID + "\x00" + value.ConnectorID
	versions := r.workspaceCredentials[key]
	current := uint64(0)
	if len(versions) > 0 {
		current = versions[len(versions)-1].Revision
	}
	if current != expected {
		return gitconnector.EncryptedWorkspaceCredential{}, gitconnector.ErrRevisionConflict
	}
	value.Revision = expected + 1
	r.workspaceCredentials[key] = append(versions, value)
	return value, nil
}

func (r *MemoryRepository) GetOAuthConfig(_ context.Context, id string) (gitconnector.OAuthConfigRecord, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	v, ok := r.oauthConfigs[id]
	if !ok {
		return v, gitconnector.ErrNotFound
	}
	return v, nil
}

func (r *MemoryRepository) SaveOAuthConfig(_ context.Context, v gitconnector.OAuthConfigRecord, expected uint64) (gitconnector.OAuthConfigRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	current := r.oauthConfigs[v.ConnectorID]
	if current.Revision != expected {
		return gitconnector.OAuthConfigRecord{}, gitconnector.ErrRevisionConflict
	}
	v.Revision = expected + 1
	r.oauthConfigs[v.ConnectorID] = v
	return v, nil
}

func (r *MemoryRepository) SaveOAuthTransaction(_ context.Context, v gitconnector.OAuthTransactionRecord) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.oauthTransactions[v.StateHash]; ok {
		return gitconnector.ErrRevisionConflict
	}
	r.oauthTransactions[v.StateHash] = v
	return nil
}

func (r *MemoryRepository) TakeOAuthTransaction(_ context.Context, hash, user string) (gitconnector.OAuthTransactionRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	v, ok := r.oauthTransactions[hash]
	if !ok || v.UserID != user {
		return gitconnector.OAuthTransactionRecord{}, gitconnector.ErrNotFound
	}
	delete(r.oauthTransactions, hash)
	return v, nil
}

func (r *MemoryRepository) CompleteOAuthCredential(_ context.Context, tx gitconnector.OAuthTransactionRecord, v gitconnector.EncryptedCredential) (gitconnector.EncryptedCredential, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	c, ok := r.connectors[tx.ConnectorID]
	if !ok || !c.Enabled || c.Revision != tx.ConnectorRevision || r.oauthConfigs[tx.ConnectorID].Revision != tx.ConfigRevision {
		return gitconnector.EncryptedCredential{}, gitconnector.ErrRevisionConflict
	}
	if r.credentials[v.UserID] == nil {
		r.credentials[v.UserID] = map[string][]gitconnector.EncryptedCredential{}
	}
	revisions := r.credentials[v.UserID][v.ConnectorID]
	var current uint64
	if len(revisions) > 0 {
		current = revisions[len(revisions)-1].Revision
	}
	if current != tx.CredentialRevision {
		return gitconnector.EncryptedCredential{}, gitconnector.ErrRevisionConflict
	}
	v.Revision = current + 1
	r.credentials[v.UserID][v.ConnectorID] = append(revisions, v)
	return v, nil
}

func (r *MemoryRepository) MutateOAuthCredential(_ context.Context, connector gitconnector.Connector, configRevision uint64, v gitconnector.EncryptedCredential, fn func(gitconnector.EncryptedCredential) (gitconnector.EncryptedCredential, error)) (gitconnector.EncryptedCredential, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if c, ok := r.connectors[connector.ID]; !ok || !c.Enabled || c.Revision != connector.Revision || r.oauthConfigs[connector.ID].Revision != configRevision {
		return gitconnector.EncryptedCredential{}, gitconnector.ErrRevisionConflict
	}
	revisions := r.credentials[v.UserID][v.ConnectorID]
	if len(revisions) == 0 {
		return gitconnector.EncryptedCredential{}, gitconnector.ErrNotFound
	}
	if !revisions[len(revisions)-1].Configured {
		return gitconnector.EncryptedCredential{}, gitconnector.ErrRevisionConflict
	}
	index, err := oauthHistoryIndex(revisions, v.Revision)
	if err != nil {
		return gitconnector.EncryptedCredential{}, err
	}
	updated, err := fn(revisions[index])
	if err != nil {
		return gitconnector.EncryptedCredential{}, err
	}
	revisions[index] = updated
	return updated, nil
}

func oauthHistoryIndex(revisions []gitconnector.EncryptedCredential, revision uint64) (int, error) {
	index := -1
	for i, item := range revisions {
		if item.Revision == revision {
			index = i
		}
		if item.Revision > revision && !item.Configured {
			return -1, gitconnector.ErrRevisionConflict
		}
	}
	if index < 0 || !revisions[index].Configured || revisions[index].AuthorizationType != "oauth" {
		return -1, gitconnector.ErrRevisionConflict
	}
	return index, nil
}
