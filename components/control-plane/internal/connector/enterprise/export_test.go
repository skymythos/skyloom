package enterpriseconnector

import (
	"context"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	DefaultOrganizationID    = defaultOrganizationID
	LoginChallengeTTL        = loginChallengeTTL
	LarkRefreshResponseLimit = larkRefreshResponseLimit
	CredentialRefreshAhead   = credentialRefreshAhead
	CredentialRefreshLease   = credentialRefreshLease
	CredentialRefreshBudget  = credentialRefreshBudget
	CredentialRefreshBackoff = credentialRefreshBackoff
)

type (
	ServiceImpl            = service
	ProviderRuntime        = providerRuntime
	GrantedCredential      = grantedCredential
	FetchedDocument        = fetchedDocument
	LarkApplicationScope   = larkApplicationScope
	LarkDriveFile          = larkDriveFile
	LarkRefreshFailure     = larkRefreshFailure
	OfficialTenantVerifier = officialTenantVerifier
)

type TestRuntimeConfig struct {
	Provider         Provider
	Revision         uint64
	LoginEnabled     bool
	ContentEnabled   bool
	LarkCLIEnabled   bool
	AppID            string
	MessageEnabled   bool
	AutoProvision    bool
	ConnectionID     string
	ExternalTenantID string
	Managed          bool
}

var (
	HasScopes                    = hasScopes
	DriveSourceNode              = driveSourceNode
	LarkDocumentRef              = larkDocumentRef
	LarkTreeRootRef              = larkTreeRootRef
	MapDocumentSyncError         = mapDocumentSyncError
	SlackFileID                  = slackFileID
	SupportedProviderDescriptors = supportedProviderDescriptors
	ConnectorGrant               = connectorGrant
	RuntimeForConfig             = runtimeForConfig
	ProviderRedirectURI          = providerRedirectURI
	NewID                        = newID
	ExternalKnowledgePath        = externalKnowledgePath
	ProviderCallbacks            = providerCallbacks
	ProviderAPIOrigin            = providerAPIOrigin
	ProviderConfigKey            = providerConfigKey
)

func NewServiceForTest(repo Repository, cipher SecretCipher, now func() time.Time) *service {
	return &service{repository: repo, cipher: cipher, now: now}
}

func NewOfficialTenantVerifierForTest(client *http.Client) *officialTenantVerifier {
	return &officialTenantVerifier{client: client}
}

func (v *officialTenantVerifier) VerifyForTest(ctx context.Context, origin, appID, secret string) (VerifiedTenant, error) {
	return v.verify(ctx, origin, appID, secret)
}

func (s *service) NowForTest() time.Time { return s.now() }

func (s *service) SetNowForTest(fn func() time.Time) { s.now = fn }

func (s *service) SetNewIDForTest(fn func(string) (string, error)) { s.newID = fn }

func (s *service) GetRepositoryForTest() Repository { return s.repository }

func (s *service) SetRepositoryForTest(r Repository) { s.repository = r }

func (s *service) SetCipherForTest(c SecretCipher) { s.cipher = c }

func (s *service) ClearProvidersForTest() {
	s.providerMu.Lock()
	defer s.providerMu.Unlock()
	s.providers = make(map[string]providerRuntime)
}

func (s *service) StoreRuntimeForTest(orgID, id string, cfg TestRuntimeConfig) {
	s.storeRuntime(orgID, id, providerRuntime{
		provider:         cfg.Provider,
		revision:         cfg.Revision,
		loginEnabled:     cfg.LoginEnabled,
		contentEnabled:   cfg.ContentEnabled,
		larkCLIEnabled:   cfg.LarkCLIEnabled,
		appID:            cfg.AppID,
		messageEnabled:   cfg.MessageEnabled,
		autoProvision:    cfg.AutoProvision,
		connectionID:     cfg.ConnectionID,
		externalTenantID: cfg.ExternalTenantID,
		managed:          cfg.Managed,
	})
}

func (s *service) BumpProviderRevisionForTest() {
	s.providerMu.Lock()
	defer s.providerMu.Unlock()
	for k, rt := range s.providers {
		rt.revision++
		s.providers[k] = rt
	}
}

func (s *service) ReplaceProviderForTest(ctx context.Context, orgID, id string, purpose Purpose, p Provider) bool {
	rt, ok := s.provider(ctx, orgID, id, purpose)
	if !ok {
		return false
	}
	rt.provider = p
	s.storeRuntime(orgID, id, rt)
	return true
}

func SlackConfigPtr(a *SlackAdapter) *SlackConfig { return &a.config }

func LarkConfigPtr(a *LarkAdapter) *LarkConfig { return &a.config }

func SetLarkClientForTest(a *LarkAdapter, c *http.Client) { a.client = c }

func PoolForTest(r *PostgresRepository) *pgxpool.Pool { return r.pool }

func NewLarkRefreshFailureForTest(code int, retry bool) *larkRefreshFailure {
	return &larkRefreshFailure{code: code, retry: retry}
}

func (e *larkRefreshFailure) CodeForTest() int { return e.code }

func (e *larkRefreshFailure) RetryForTest() bool { return e.retry }

func (r providerRuntime) ProviderForTest() Provider { return r.provider }

func (r providerRuntime) ConnectionIDForTest() string { return r.connectionID }

func (v *officialTenantVerifier) ClientForTest() *http.Client { return v.client }

func (s *service) SetIssuerForTest(i LoginIssuer) { s.issuer = i }

func (s *service) WrapForTest(ctx context.Context, plaintext, aad []byte) (tokenEnvelope, error) {
	return s.wrap(ctx, plaintext, aad)
}

func (s *service) DecodeConnectionGrantForTest(ctx context.Context, c ContentConnection, cred connectionCredential) (grantedCredential, error) {
	return s.decodeConnectionGrant(ctx, c, cred)
}
