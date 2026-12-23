package enterpriseconnectortest

import (
	"bytes"
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
)

type MemoryRepository struct {
	mu              sync.Mutex
	authorizations  map[string]enterpriseconnector.AuthorizationTransaction
	connections     map[string]memoryConnection
	runs            []enterpriseconnector.SyncRun
	providerConfigs map[string]enterpriseconnector.ProviderConfigRecord
	policies        map[string]enterpriseconnector.OrganizationIMPolicy
	imGenerations   map[string]memoryIMGeneration
	loginChallenges map[string]enterpriseconnector.LoginChallengeRecord
}

type memoryIMGeneration struct {
	generation uint64
	scopeKey   string
}

type memoryConnection struct {
	connection enterpriseconnector.ContentConnection
	credential enterpriseconnector.ConnectionCredential
}

func NewMemoryRepository() *MemoryRepository {
	return &MemoryRepository{
		authorizations:  map[string]enterpriseconnector.AuthorizationTransaction{},
		connections:     map[string]memoryConnection{},
		providerConfigs: map[string]enterpriseconnector.ProviderConfigRecord{},
		policies:        map[string]enterpriseconnector.OrganizationIMPolicy{},
		imGenerations:   map[string]memoryIMGeneration{},
		loginChallenges: map[string]enterpriseconnector.LoginChallengeRecord{},
	}
}

func (r *MemoryRepository) CreateLoginChallenge(ctx context.Context, value enterpriseconnector.LoginChallengeRecord) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if value.ID == "" || len(value.BrowserNonceHash) == 0 || len(value.OAuthStateHash) == 0 || value.State != enterpriseconnector.LoginChallengePending || value.ExpiresAt.IsZero() {
		return enterpriseconnector.ErrInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.loginChallenges[value.ID]; exists {
		return enterpriseconnector.ErrInvalid
	}
	r.loginChallenges[value.ID] = cloneLoginChallenge(value)
	return nil
}

func (r *MemoryRepository) GetLoginChallenge(ctx context.Context, id string) (enterpriseconnector.LoginChallengeRecord, error) {
	if err := ctx.Err(); err != nil {
		return enterpriseconnector.LoginChallengeRecord{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	value, ok := r.loginChallenges[id]
	if !ok {
		return enterpriseconnector.LoginChallengeRecord{}, enterpriseconnector.ErrNotFound
	}
	return cloneLoginChallenge(value), nil
}

func (r *MemoryRepository) FindLoginChallengeByOAuthStateHash(ctx context.Context, stateHash []byte) (enterpriseconnector.LoginChallengeRecord, error) {
	if err := ctx.Err(); err != nil {
		return enterpriseconnector.LoginChallengeRecord{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, value := range r.loginChallenges {
		if bytes.Equal(value.OAuthStateHash, stateHash) {
			return cloneLoginChallenge(value), nil
		}
	}
	return enterpriseconnector.LoginChallengeRecord{}, enterpriseconnector.ErrNotFound
}

func (r *MemoryRepository) AuthorizeLoginChallenge(ctx context.Context, id string, stateHash []byte, outcome enterpriseconnector.LoginChallengeOutcome, now time.Time) (enterpriseconnector.LoginChallengeRecord, error) {
	if err := ctx.Err(); err != nil {
		return enterpriseconnector.LoginChallengeRecord{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	value, ok := r.loginChallenges[id]
	if !ok || value.State != enterpriseconnector.LoginChallengePending || !now.Before(value.ExpiresAt) || !bytes.Equal(value.OAuthStateHash, stateHash) {
		return enterpriseconnector.LoginChallengeRecord{}, enterpriseconnector.ErrAuthorization
	}
	value.State = enterpriseconnector.LoginChallengeAuthorized
	value.Outcome = outcome
	value.AuthorizedAt = copyTime(&now)
	r.loginChallenges[id] = value
	return cloneLoginChallenge(value), nil
}

func (r *MemoryRepository) CompleteLoginChallenge(ctx context.Context, id string, nonceHash []byte, now time.Time) (enterpriseconnector.LoginChallengeRecord, error) {
	if err := ctx.Err(); err != nil {
		return enterpriseconnector.LoginChallengeRecord{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	value, ok := r.loginChallenges[id]
	if !ok || value.State != enterpriseconnector.LoginChallengeAuthorized || !now.Before(value.ExpiresAt) || !bytes.Equal(value.BrowserNonceHash, nonceHash) {
		return enterpriseconnector.LoginChallengeRecord{}, enterpriseconnector.ErrAuthorization
	}
	value.State = enterpriseconnector.LoginChallengeCompleted
	value.CompletedAt = copyTime(&now)
	r.loginChallenges[id] = value
	return cloneLoginChallenge(value), nil
}

func (r *MemoryRepository) CancelLoginChallenge(ctx context.Context, id string, nonceHash []byte, now time.Time) (enterpriseconnector.LoginChallengeRecord, error) {
	if err := ctx.Err(); err != nil {
		return enterpriseconnector.LoginChallengeRecord{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	value, ok := r.loginChallenges[id]
	if !ok || (value.State != enterpriseconnector.LoginChallengePending && value.State != enterpriseconnector.LoginChallengeAuthorized) || !now.Before(value.ExpiresAt) || !bytes.Equal(value.BrowserNonceHash, nonceHash) {
		return enterpriseconnector.LoginChallengeRecord{}, enterpriseconnector.ErrAuthorization
	}
	value.State = enterpriseconnector.LoginChallengeCanceled
	value.CanceledAt = copyTime(&now)
	r.loginChallenges[id] = value
	return cloneLoginChallenge(value), nil
}

func (r *MemoryRepository) CreateAuthorization(ctx context.Context, value enterpriseconnector.AuthorizationTransaction) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.authorizations[string(value.StateHash)] = cloneAuthorization(value)
	return nil
}

func (r *MemoryRepository) ConsumeAuthorization(ctx context.Context, stateHash []byte, now time.Time) (enterpriseconnector.AuthorizationTransaction, error) {
	if err := ctx.Err(); err != nil {
		return enterpriseconnector.AuthorizationTransaction{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	value, ok := r.authorizations[string(stateHash)]
	if !ok || value.ConsumedAt != nil || !now.Before(value.ExpiresAt) || !bytes.Equal(value.StateHash, stateHash) {
		return enterpriseconnector.AuthorizationTransaction{}, enterpriseconnector.ErrAuthorizationExpired
	}
	consumed := now
	value.ConsumedAt = &consumed
	r.authorizations[string(stateHash)] = value
	return cloneAuthorization(value), nil
}

func (r *MemoryRepository) SaveConnection(ctx context.Context, connection enterpriseconnector.ContentConnection, credential enterpriseconnector.ConnectionCredential) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if connection.ID == "" || credential.ConnectionID != connection.ID {
		return enterpriseconnector.ErrInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if connection.Revision == 0 {
		connection.Revision = 1
	}
	credential.Generation = 1
	credential.RefreshState = enterpriseconnector.RefreshIdle
	credential.RefreshLeaseID = ""
	credential.RefreshDeadline = nil
	credential.RefreshRetryAt = nil
	r.connections[connection.ID] = memoryConnection{connection: cloneConnection(connection), credential: cloneCredential(credential)}
	return nil
}

func (r *MemoryRepository) GetConnection(ctx context.Context, id string) (enterpriseconnector.ContentConnection, enterpriseconnector.ConnectionCredential, error) {
	if err := ctx.Err(); err != nil {
		return enterpriseconnector.ContentConnection{}, enterpriseconnector.ConnectionCredential{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	value, ok := r.connections[id]
	if !ok {
		return enterpriseconnector.ContentConnection{}, enterpriseconnector.ConnectionCredential{}, enterpriseconnector.ErrNotFound
	}
	return cloneConnection(value.connection), cloneCredential(value.credential), nil
}

func (r *MemoryRepository) UpdateCredential(ctx context.Context, id string, credential enterpriseconnector.ConnectionCredential, now time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	value, ok := r.connections[id]
	if !ok || value.connection.Status != enterpriseconnector.ConnectionActive {
		return enterpriseconnector.ErrNotFound
	}
	if value.credential.RefreshState == enterpriseconnector.RefreshPending || value.credential.RefreshState == enterpriseconnector.RefreshReauthorize {
		return enterpriseconnector.ErrRevisionConflict
	}
	credential.Generation = value.credential.Generation + 1
	credential.RefreshState = enterpriseconnector.RefreshIdle
	credential.RefreshLeaseID = ""
	credential.RefreshDeadline = nil
	credential.RefreshRetryAt = nil
	value.credential = cloneCredential(credential)
	value.connection.ExpiresAt = copyTime(credential.ExpiresAt)
	value.connection.UpdatedAt = now
	r.connections[id] = value
	return nil
}

func (r *MemoryRepository) ListConnections(ctx context.Context, workspaceID, ownerID string) ([]enterpriseconnector.ContentConnection, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	values := []enterpriseconnector.ContentConnection{}
	for _, value := range r.connections {
		if value.connection.WorkspaceID == workspaceID && value.connection.OwnerUserID == ownerID {
			values = append(values, cloneConnection(value.connection))
		}
	}
	return values, nil
}

func (r *MemoryRepository) RevokeConnection(ctx context.Context, id string, now time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	value, ok := r.connections[id]
	if !ok {
		return enterpriseconnector.ErrNotFound
	}
	value.connection.Status, value.connection.UpdatedAt = enterpriseconnector.ConnectionRevoked, now
	value.connection.Revision++
	value.connection.RevokedAt = &now
	value.credential = enterpriseconnector.ConnectionCredential{ConnectionID: id}
	r.connections[id] = value
	return nil
}

func (r *MemoryRepository) RecordSyncRun(ctx context.Context, run enterpriseconnector.SyncRun) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.runs = append(r.runs, run)
	return nil
}

func (r *MemoryRepository) ListProviderConfigs(ctx context.Context, organizationID string) ([]enterpriseconnector.ProviderConfigRecord, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	values := make([]enterpriseconnector.ProviderConfigRecord, 0, len(r.providerConfigs))
	for _, value := range r.providerConfigs {
		if organizationID == "" || value.Config.OrganizationID == organizationID {
			values = append(values, value)
		}
	}
	sort.Slice(values, func(i, j int) bool { return values[i].Config.ID < values[j].Config.ID })
	return values, nil
}

func (r *MemoryRepository) GetProviderConfig(ctx context.Context, organizationID, id string) (enterpriseconnector.ProviderConfigRecord, error) {
	if err := ctx.Err(); err != nil {
		return enterpriseconnector.ProviderConfigRecord{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	value, exists := r.providerConfigs[providerConfigKey(organizationID, id)]
	if !exists {
		return enterpriseconnector.ProviderConfigRecord{}, enterpriseconnector.ErrNotFound
	}
	return value, nil
}

func (r *MemoryRepository) SaveProviderConfig(ctx context.Context, value enterpriseconnector.ProviderConfigRecord, secret *enterpriseconnector.TokenEnvelope, expected uint64) (enterpriseconnector.ProviderConfigRecord, error) {
	if err := ctx.Err(); err != nil {
		return enterpriseconnector.ProviderConfigRecord{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	key := providerConfigKey(value.Config.OrganizationID, value.Config.ID)
	current, exists := r.providerConfigs[key]
	if (!exists && expected != 0) || (exists && current.Config.Revision != expected) {
		return enterpriseconnector.ProviderConfigRecord{}, enterpriseconnector.ErrRevisionConflict
	}
	value.Config.Revision = expected + 1
	if secret != nil {
		value.Secret = *secret
		value.SecretRevision = value.Config.Revision
	} else if exists {
		value.Secret = current.Secret
		value.SecretRevision = current.SecretRevision
	}
	value.Config.SecretConfigured = value.Secret.Ciphertext != "" && value.Secret.KeyVersion != ""
	r.providerConfigs[key] = value
	r.advanceIMGenerationLocked(value.Config.OrganizationID)
	return value, nil
}

func (r *MemoryRepository) GetOrganizationIMPolicy(ctx context.Context, organizationID string) (enterpriseconnector.OrganizationIMPolicy, error) {
	if err := ctx.Err(); err != nil {
		return enterpriseconnector.OrganizationIMPolicy{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	value, exists := r.policies[organizationID]
	if !exists {
		return enterpriseconnector.OrganizationIMPolicy{}, enterpriseconnector.ErrNotFound
	}
	return value, nil
}

func (r *MemoryRepository) SaveOrganizationIMPolicy(ctx context.Context, value enterpriseconnector.OrganizationIMPolicy, expected uint64) (enterpriseconnector.OrganizationIMPolicy, error) {
	if err := ctx.Err(); err != nil {
		return enterpriseconnector.OrganizationIMPolicy{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	current, exists := r.policies[value.OrganizationID]
	if (!exists && expected != 0) || (exists && current.Revision != expected) {
		return enterpriseconnector.OrganizationIMPolicy{}, enterpriseconnector.ErrRevisionConflict
	}
	value.Revision = expected + 1
	r.policies[value.OrganizationID] = value
	r.advanceIMGenerationLocked(value.OrganizationID)
	return value, nil
}

func (r *MemoryRepository) GetOrganizationIMSnapshot(ctx context.Context, organizationID string) (enterpriseconnector.OrganizationIMSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return enterpriseconnector.OrganizationIMSnapshot{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	snapshot := r.imSnapshotLocked(organizationID)
	snapshot.Generation = r.imGenerations[organizationID].generation
	return snapshot, nil
}

func (r *MemoryRepository) imSnapshotLocked(organizationID string) enterpriseconnector.OrganizationIMSnapshot {
	var snapshot enterpriseconnector.OrganizationIMSnapshot
	policy, exists := r.policies[organizationID]
	if !exists {
		return snapshot
	}
	snapshot.Policy = &policy
	if policy.ActiveProvider != "" {
		if config, found := r.providerConfigs[providerConfigKey(organizationID, policy.ActiveProvider)]; found {
			cloned := config
			snapshot.ActiveConfig = &cloned
		}
	}
	return snapshot
}

func (r *MemoryRepository) advanceIMGenerationLocked(organizationID string) {
	snapshot := r.imSnapshotLocked(organizationID)
	key := enterpriseconnector.EffectiveIMScopeKey(snapshot.Policy, snapshot.ActiveConfig)
	current := r.imGenerations[organizationID]
	if current.scopeKey != key {
		r.imGenerations[organizationID] = memoryIMGeneration{generation: current.generation + 1, scopeKey: key}
	}
}

func providerConfigKey(organizationID, provider string) string {
	return organizationID + "\x00" + strings.ToLower(strings.TrimSpace(provider))
}

func cloneStrings(values []string) []string { return append([]string(nil), values...) }

func copyTime(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	copied := *value
	return &copied
}

func cloneLoginChallenge(value enterpriseconnector.LoginChallengeRecord) enterpriseconnector.LoginChallengeRecord {
	value.BrowserNonceHash = append([]byte(nil), value.BrowserNonceHash...)
	value.OAuthStateHash = append([]byte(nil), value.OAuthStateHash...)
	value.AuthorizedAt = copyTime(value.AuthorizedAt)
	value.CanceledAt = copyTime(value.CanceledAt)
	value.CompletedAt = copyTime(value.CompletedAt)
	return value
}

func cloneAuthorization(value enterpriseconnector.AuthorizationTransaction) enterpriseconnector.AuthorizationTransaction {
	value.StateHash = append([]byte(nil), value.StateHash...)
	value.BrowserProofHash = append([]byte(nil), value.BrowserProofHash...)
	value.ConsumedAt = copyTime(value.ConsumedAt)
	return value
}

func cloneConnection(value enterpriseconnector.ContentConnection) enterpriseconnector.ContentConnection {
	value.GrantedScopes = cloneStrings(value.GrantedScopes)
	value.ExpiresAt = copyTime(value.ExpiresAt)
	value.RevokedAt = copyTime(value.RevokedAt)
	return value
}

func cloneCredential(value enterpriseconnector.ConnectionCredential) enterpriseconnector.ConnectionCredential {
	value.ExpiresAt = copyTime(value.ExpiresAt)
	value.RefreshTokenExpiresAt = copyTime(value.RefreshTokenExpiresAt)
	value.RefreshDeadline = copyTime(value.RefreshDeadline)
	value.RefreshRetryAt = copyTime(value.RefreshRetryAt)
	return value
}

func (r *MemoryRepository) RunCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.runs)
}

func (r *MemoryRepository) SyncRuns() []enterpriseconnector.SyncRun {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]enterpriseconnector.SyncRun(nil), r.runs...)
}

func (r *MemoryRepository) AuthorizationTransactionsCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.authorizations)
}

func (r *MemoryRepository) MutateConnectionForTest(id string, fn func(*enterpriseconnector.ContentConnection, *enterpriseconnector.ConnectionCredential)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if v, ok := r.connections[id]; ok {
		fn(&v.connection, &v.credential)
		r.connections[id] = v
	}
}

func (r *MemoryRepository) MutateAuthorizationsForTest(fn func(enterpriseconnector.AuthorizationTransaction) enterpriseconnector.AuthorizationTransaction) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for k, tx := range r.authorizations {
		r.authorizations[k] = fn(tx)
	}
}

func (r *MemoryRepository) AuthorizationsCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.authorizations)
}

func (r *MemoryRepository) ConnectionsCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.connections)
}

var (
	_ enterpriseconnector.Repository               = (*MemoryRepository)(nil)
	_ enterpriseconnector.LoginChallengeRepository = (*MemoryRepository)(nil)
)
