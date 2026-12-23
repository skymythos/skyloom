package customconnectortest

import (
	"bytes"
	"context"
	"sort"
	"sync"
	"time"

	customconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/custom"
)

type MemoryRepository struct {
	mu             sync.Mutex
	connectors     map[string]customconnector.ConnectorRecord
	transactions   map[string]customconnector.AuthorizationTransaction
	authorizations map[string]customconnector.AuthorizationRecord
}

func NewMemoryRepository() *MemoryRepository {
	return &MemoryRepository{
		connectors:     map[string]customconnector.ConnectorRecord{},
		transactions:   map[string]customconnector.AuthorizationTransaction{},
		authorizations: map[string]customconnector.AuthorizationRecord{},
	}
}

func connectorKey(workspaceID, connectorID string) string { return workspaceID + "\x00" + connectorID }
func authorizationKey(userID, workspaceID, connectorID string) string {
	return userID + "\x00" + workspaceID + "\x00" + connectorID
}

func (r *MemoryRepository) ListConnectors(ctx context.Context, workspaceID string, includeHidden bool) ([]customconnector.ConnectorRecord, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	values := []customconnector.ConnectorRecord{}
	for _, value := range r.connectors {
		if value.WorkspaceID == workspaceID && (includeHidden || value.Exposed) {
			values = append(values, cloneConnectorRecord(value))
		}
	}
	sort.Slice(values, func(i, j int) bool { return values[i].ID < values[j].ID })
	return values, nil
}

func (r *MemoryRepository) GetConnector(ctx context.Context, workspaceID, connectorID string) (customconnector.ConnectorRecord, error) {
	if err := ctx.Err(); err != nil {
		return customconnector.ConnectorRecord{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	value, ok := r.connectors[connectorKey(workspaceID, connectorID)]
	if !ok {
		return customconnector.ConnectorRecord{}, customconnector.ErrNotFound
	}
	return cloneConnectorRecord(value), nil
}

func (r *MemoryRepository) validateSaveConnectorLocked(key string, value customconnector.ConnectorRecord, expected uint64) (customconnector.ConnectorRecord, bool, error) {
	current, exists := r.connectors[key]
	if (!exists && expected != 0) || (exists && current.Revision != expected) {
		return customconnector.ConnectorRecord{}, false, customconnector.ErrRevisionConflict
	}
	for otherKey, other := range r.connectors {
		if otherKey != key && other.WorkspaceID == value.WorkspaceID && other.EnvironmentName == value.EnvironmentName {
			return customconnector.ConnectorRecord{}, false, customconnector.ErrRevisionConflict
		}
	}
	return current, exists, nil
}

func (r *MemoryRepository) SaveConnector(ctx context.Context, value customconnector.ConnectorRecord, secret *customconnector.TokenEnvelope, expected uint64) (customconnector.ConnectorRecord, error) {
	if err := ctx.Err(); err != nil {
		return customconnector.ConnectorRecord{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	key := connectorKey(value.WorkspaceID, value.ID)
	current, exists, err := r.validateSaveConnectorLocked(key, value, expected)
	if err != nil {
		return customconnector.ConnectorRecord{}, err
	}
	value.Revision = expected + 1
	if secret != nil {
		value.Secret = *secret
	} else if exists {
		value.Secret = current.Secret
	}
	if value.Secret.Ciphertext == "" {
		return customconnector.ConnectorRecord{}, customconnector.ErrSecretUnavailable
	}
	r.connectors[key] = cloneConnectorRecord(value)
	return cloneConnectorRecord(value), nil
}

func (r *MemoryRepository) DeleteConnector(ctx context.Context, workspaceID, connectorID string, expected uint64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	key := connectorKey(workspaceID, connectorID)
	value, ok := r.connectors[key]
	if !ok {
		return customconnector.ErrNotFound
	}
	if value.Revision != expected {
		return customconnector.ErrRevisionConflict
	}
	delete(r.connectors, key)
	for key, auth := range r.authorizations {
		if auth.WorkspaceID == workspaceID && auth.ConnectorID == connectorID {
			delete(r.authorizations, key)
		}
	}
	return nil
}

func (r *MemoryRepository) CreateAuthorization(ctx context.Context, value customconnector.AuthorizationTransaction) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.transactions[string(value.StateHash)] = cloneTransaction(value)
	return nil
}

func (r *MemoryRepository) ConsumeAuthorization(ctx context.Context, hash []byte, now time.Time) (customconnector.AuthorizationTransaction, error) {
	if err := ctx.Err(); err != nil {
		return customconnector.AuthorizationTransaction{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	value, ok := r.transactions[string(hash)]
	if !ok || value.ConsumedAt != nil || !now.Before(value.ExpiresAt) || !bytes.Equal(value.StateHash, hash) {
		return customconnector.AuthorizationTransaction{}, customconnector.ErrAuthorization
	}
	value.ConsumedAt = &now
	value.AuthorizationRevision = r.authorizations[authorizationKey(value.OwnerUserID, value.WorkspaceID, value.ConnectorID)].Revision
	r.transactions[string(hash)] = value
	return cloneTransaction(value), nil
}

func (r *MemoryRepository) ListAuthorizations(ctx context.Context, userID, workspaceID string) ([]customconnector.AuthorizationRecord, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	values := []customconnector.AuthorizationRecord{}
	for _, value := range r.authorizations {
		if value.OwnerUserID == userID && value.WorkspaceID == workspaceID {
			values = append(values, cloneAuthorizationRecord(value))
		}
	}
	sort.Slice(values, func(i, j int) bool { return values[i].ConnectorID < values[j].ConnectorID })
	return values, nil
}

func (r *MemoryRepository) GetAuthorization(ctx context.Context, userID, workspaceID, connectorID string) (customconnector.AuthorizationRecord, error) {
	if err := ctx.Err(); err != nil {
		return customconnector.AuthorizationRecord{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	value, ok := r.authorizations[authorizationKey(userID, workspaceID, connectorID)]
	if !ok {
		return customconnector.AuthorizationRecord{}, customconnector.ErrNotFound
	}
	return cloneAuthorizationRecord(value), nil
}

func (r *MemoryRepository) SaveAuthorization(ctx context.Context, value customconnector.AuthorizationRecord, expected uint64) (customconnector.AuthorizationRecord, error) {
	if err := ctx.Err(); err != nil {
		return customconnector.AuthorizationRecord{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	key := authorizationKey(value.OwnerUserID, value.WorkspaceID, value.ConnectorID)
	current, exists := r.authorizations[key]
	if (!exists && expected != 0) || (exists && current.Revision != expected) {
		return customconnector.AuthorizationRecord{}, customconnector.ErrRevisionConflict
	}
	value.Revision = expected + 1
	value.RefreshStartedAt = nil
	r.authorizations[key] = cloneAuthorizationRecord(value)
	return cloneAuthorizationRecord(value), nil
}

func (r *MemoryRepository) RevokeAuthorization(ctx context.Context, userID, workspaceID, connectorID string, expected uint64, at time.Time) (customconnector.AuthorizationRecord, error) {
	if err := ctx.Err(); err != nil {
		return customconnector.AuthorizationRecord{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	key := authorizationKey(userID, workspaceID, connectorID)
	value, ok := r.authorizations[key]
	if !ok {
		return customconnector.AuthorizationRecord{}, customconnector.ErrNotFound
	}
	if value.Revision != expected {
		return customconnector.AuthorizationRecord{}, customconnector.ErrRevisionConflict
	}
	value.Configured, value.Revision, value.UpdatedAt, value.Token = false, expected+1, &at, customconnector.TokenEnvelope{}
	value.RefreshStartedAt = nil
	r.authorizations[key] = value
	for hash, pending := range r.transactions {
		if pending.OwnerUserID == userID && pending.WorkspaceID == workspaceID && pending.ConnectorID == connectorID && pending.ConsumedAt == nil {
			pending.ConsumedAt = &at
			r.transactions[hash] = pending
		}
	}
	return cloneAuthorizationRecord(value), nil
}

func (r *MemoryRepository) ClaimRefresh(ctx context.Context, expected customconnector.AuthorizationRecord, now time.Time) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	key := authorizationKey(expected.OwnerUserID, expected.WorkspaceID, expected.ConnectorID)
	current, exists := r.authorizations[key]
	if !exists || !current.Configured || current.Revision != expected.Revision || current.RefreshStartedAt != nil {
		return false, nil
	}
	current.RefreshStartedAt = &now
	r.authorizations[key] = current
	return true, nil
}

func (r *MemoryRepository) RawConnectorCiphertext(workspaceID, connectorID string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.connectors[connectorKey(workspaceID, connectorID)].Secret.Ciphertext
}

func (r *MemoryRepository) RawAuthorizationCiphertext(userID, workspaceID, connectorID string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.authorizations[authorizationKey(userID, workspaceID, connectorID)].Token.Ciphertext
}

func cloneStrings(values []string) []string { return append([]string{}, values...) }

func cloneTime(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

func cloneStatus(value customconnector.AuthorizationStatus) customconnector.AuthorizationStatus {
	value.GrantedScopes = cloneStrings(value.GrantedScopes)
	value.ExpiresAt, value.UpdatedAt = cloneTime(value.ExpiresAt), cloneTime(value.UpdatedAt)
	return value
}

func cloneConnectorRecord(value customconnector.ConnectorRecord) customconnector.ConnectorRecord {
	value.Scopes = cloneStrings(value.Scopes)
	value.NotificationOrigins = cloneStrings(value.NotificationOrigins)
	return value
}

func cloneTransaction(value customconnector.AuthorizationTransaction) customconnector.AuthorizationTransaction {
	value.StateHash = append([]byte(nil), value.StateHash...)
	value.ConsumedAt = cloneTime(value.ConsumedAt)
	return value
}

func cloneAuthorizationRecord(value customconnector.AuthorizationRecord) customconnector.AuthorizationRecord {
	value.RefreshStartedAt = cloneTime(value.RefreshStartedAt)
	value.AuthorizationStatus = cloneStatus(value.AuthorizationStatus)
	return value
}
