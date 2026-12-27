package enterpriseconnector

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

const authorizationTTL = 10 * time.Minute
const defaultOrganizationID = "00000000-0000-4000-8000-000000000001"

var supportedProviderDescriptors = []struct{ id, name string }{
	{"lark", "Lark"},
	{"feishu", "飞书"},
	{"slack", "Slack"},
	{"wecom", "企业微信"},
	{"dingtalk", "钉钉"},
}

type service struct {
	repository     Repository
	providerMu     sync.RWMutex
	providers      map[string]providerRuntime
	issuer         LoginIssuer
	importer       KnowledgeImporter
	cipher         SecretCipher
	bindingGuard   IdentityBindingGuard
	tenantVerifier TenantVerifier
	observer       ProviderConfigObserver
	consoleBaseURL func(context.Context) (string, error)
	now            func() time.Time
	newID          func(string) (string, error)
	larkScopeMu    sync.Mutex
	larkScopes     map[string]cachedLarkScopes
}

type cachedLarkScopes struct {
	scopes    []string
	expiresAt time.Time
}

type providerRuntime struct {
	provider       Provider
	revision       uint64
	loginEnabled   bool
	contentEnabled bool
	larkCLIEnabled bool

	appID            string
	messageEnabled   bool
	autoProvision    bool
	connectionID     string
	externalTenantID string
	managed          bool
}

type Config struct {
	Repository   Repository
	Providers    []Provider
	Issuer       LoginIssuer
	Importer     KnowledgeImporter
	Cipher       SecretCipher
	BindingGuard IdentityBindingGuard
	// TenantVerifier discovers the tenant behind Lark/Feishu application
	// credentials. Nil selects the official Open API implementation.
	TenantVerifier TenantVerifier
	// ConfigObserver is optional and receives every persisted configuration.
	ConfigObserver        ProviderConfigObserver
	ResolveConsoleBaseURL func(context.Context) (string, error)
}

func New(config Config) (Service, error) {
	if config.Repository == nil || config.Issuer == nil || config.Importer == nil || config.Cipher == nil || strings.TrimSpace(config.Cipher.Version()) == "" {
		return nil, ErrInvalid
	}
	providers := make(map[string]providerRuntime, len(config.Providers))
	for _, provider := range config.Providers {
		if provider == nil || strings.TrimSpace(provider.ID()) == "" {
			return nil, ErrInvalid
		}
		id := normalizeProvider(provider.ID())
		if _, exists := providers[id]; exists {
			return nil, ErrInvalid
		}
		providers[providerConfigKey(defaultOrganizationID, id)] = providerRuntime{provider: provider, loginEnabled: true, contentEnabled: true, connectionID: providerConnectionID(defaultOrganizationID, id)}
	}
	return &service{repository: config.Repository, providers: providers, issuer: config.Issuer, importer: config.Importer, cipher: config.Cipher, bindingGuard: config.BindingGuard, tenantVerifier: defaultTenantVerifier(config.TenantVerifier), observer: config.ConfigObserver, consoleBaseURL: config.ResolveConsoleBaseURL, now: func() time.Time { return time.Now().UTC() }, newID: newID}, nil
}

// Open restores administrator-managed provider configurations before serving
// requests. New remains compatible for callers that supply static adapters.
func Open(ctx context.Context, config Config) (Service, error) {
	opened, err := New(config)
	if err != nil {
		return nil, err
	}
	value := opened.(*service)
	if err = value.reloadProviderConfigs(ctx); err != nil {
		return nil, err
	}
	return value, nil
}

func (s *service) BeginLogin(ctx context.Context, request BeginLoginRequest) (AuthorizationRedirect, error) {
	return s.begin(ctx, PurposeLogin, normalizeOrganizationID(request.OrganizationID), "", "", request.Provider, request.ReturnTo, nil)
}

func (s *service) BeginIdentityLink(ctx context.Context, principal Principal, request BeginIdentityLinkRequest) (AuthorizationRedirect, error) {
	if strings.TrimSpace(principal.SubjectID) == "" {
		return AuthorizationRedirect{}, ErrForbidden
	}
	if len(request.BrowserProofHash) != sha256.Size {
		return AuthorizationRedirect{}, ErrInvalid
	}
	organizationID, err := resolvePrincipalOrganization(principal, request.OrganizationID, "")
	if err != nil {
		return AuthorizationRedirect{}, err
	}
	return s.begin(ctx, PurposeIdentityLink, organizationID, principal.SubjectID, "", request.Provider, request.ReturnTo, request.BrowserProofHash)
}

func (s *service) BeginContentGrant(ctx context.Context, principal Principal, request BeginContentGrantRequest) (AuthorizationRedirect, error) {
	if strings.TrimSpace(principal.SubjectID) == "" || strings.TrimSpace(request.WorkspaceID) == "" || !principal.CanAccessWorkspace(request.WorkspaceID) {
		return AuthorizationRedirect{}, ErrForbidden
	}
	organizationID, err := resolvePrincipalOrganization(principal, request.OrganizationID, request.WorkspaceID)
	if err != nil {
		return AuthorizationRedirect{}, err
	}
	return s.begin(ctx, PurposeContentGrant, organizationID, principal.SubjectID, request.WorkspaceID, request.Provider, request.ReturnTo, nil)
}

func resolvePrincipalOrganization(principal Principal, requested, workspaceID string) (string, error) {
	organizationID := normalizeOrganizationID(requested)
	if workspaceID != "" {
		if assigned := principal.WorkspaceOrganizations[workspaceID]; assigned != "" {
			if requested != "" && assigned != organizationID {
				return "", ErrForbidden
			}
			organizationID = assigned
		}
	}
	if len(principal.OrganizationIDs) > 0 || len(principal.OrganizationAdminIDs) > 0 || principal.SystemAdmin {
		if !principal.CanAccessOrganization(organizationID) {
			return "", ErrForbidden
		}
	}
	return organizationID, nil
}

func (s *service) resolveBeginProvider(ctx context.Context, purpose Purpose, organizationID, providerID string) (providerRuntime, Provider, error) {
	runtime, ok := s.provider(ctx, organizationID, providerID, purpose)
	if !ok {
		return providerRuntime{}, nil, ErrProviderUnavailable
	}
	provider := runtime.provider
	if !runtime.managed || s.consoleBaseURL == nil {
		return runtime, provider, nil
	}
	base, err := s.consoleBaseURL(ctx)
	if err != nil {
		return providerRuntime{}, nil, err
	}
	if !validConsoleOrigin(base) {
		return providerRuntime{}, nil, ErrProviderUnavailable
	}
	callbackURL := providerCallbacks(ProviderConfig{ID: normalizeProvider(providerID), PublicBaseURL: base}).LoginCallbackURL
	return runtime, providerWithRedirect(provider, callbackURL), nil
}

func (s *service) begin(ctx context.Context, purpose Purpose, organizationID, ownerID, workspaceID, providerID, returnTo string, browserProofHash []byte) (AuthorizationRedirect, error) {
	runtime, provider, err := s.resolveBeginProvider(ctx, purpose, organizationID, providerID)
	if err != nil {
		return AuthorizationRedirect{}, err
	}
	if !safeReturnTo(returnTo) {
		return AuthorizationRedirect{}, ErrInvalid
	}
	id, err := s.newID("oauth-")
	if err != nil {
		return AuthorizationRedirect{}, err
	}
	state, err := randomText(32)
	if err != nil {
		return AuthorizationRedirect{}, err
	}
	verifier, err := randomText(48)
	if err != nil {
		return AuthorizationRedirect{}, err
	}
	nonce, err := randomText(24)
	if err != nil {
		return AuthorizationRedirect{}, err
	}
	wrapped, err := s.wrap(ctx, []byte(verifier), []byte("enterpriseconnector:oauth:"+id))
	if err != nil {
		return AuthorizationRedirect{}, err
	}
	now := s.now()
	stateHash := sha256.Sum256([]byte(state))
	tx := authorizationTransaction{ID: id, OrganizationID: organizationID, Purpose: purpose, Provider: normalizeProvider(providerID), ProviderRevision: runtime.revision, StateHash: stateHash[:], Verifier: wrapped, Nonce: nonce, OwnerUserID: ownerID, WorkspaceID: workspaceID, BrowserProofHash: append([]byte(nil), browserProofHash...), ReturnTo: returnTo, RedirectURI: providerRedirectURI(provider, purpose), CreatedAt: now, ExpiresAt: now.Add(authorizationTTL)}
	url, err := provider.AuthorizationURL(ctx, AuthorizationRequest{Purpose: purpose, State: state, Nonce: nonce, CodeChallenge: codeChallenge(verifier), RedirectURI: providerRedirectURI(provider, purpose)})
	if err != nil {
		return AuthorizationRedirect{}, err
	}
	if err = s.repository.CreateAuthorization(ctx, tx); err != nil {
		return AuthorizationRedirect{}, err
	}
	return AuthorizationRedirect{URL: url, ExpiresAt: tx.ExpiresAt}, nil
}

// FinishAuthorization 在统一回调中只消费一次 state，并以服务端事务用途分流。
// 例如 content_grant 只保存成员连接；重放、过期或跨 Provider 的 state 均拒绝。
func (s *service) FinishAuthorization(ctx context.Context, callback OAuthCallback) (AuthorizationOutcome, error) {
	tx, verifier, runtime, err := s.consume(ctx, "", callback)
	outcome := AuthorizationOutcome{Purpose: tx.Purpose}
	if err != nil {
		return outcome, err
	}
	switch tx.Purpose {
	case PurposeLogin:
		outcome.Login, err = s.finishLogin(ctx, callback, tx, verifier, runtime)
	case PurposeContentGrant:
		outcome.Connection, err = s.finishContentGrant(ctx, callback, tx, verifier, runtime)
	case PurposeIdentityLink:
		outcome.IdentityLink, err = s.finishIdentityLink(ctx, callback, tx, verifier, runtime)
	}
	return outcome, err
}

func (s *service) FinishLogin(ctx context.Context, callback OAuthCallback) (LoginOutcome, error) {
	tx, verifier, runtime, err := s.consume(ctx, PurposeLogin, callback)
	if err != nil {
		return LoginOutcome{}, err
	}
	return s.finishLogin(ctx, callback, tx, verifier, runtime)
}

func (s *service) exchangeLoginIdentity(ctx context.Context, callback OAuthCallback, tx authorizationTransaction, verifier string, runtime providerRuntime) (ExternalIdentity, error) {
	identity, err := runtime.provider.ExchangeLogin(ctx, strings.TrimSpace(callback.Code), verifier, tx.Nonce)
	if err != nil {
		return ExternalIdentity{}, err
	}
	if normalizeProvider(identity.Provider) != tx.Provider || strings.TrimSpace(identity.Issuer) == "" || strings.TrimSpace(identity.Subject) == "" {
		return ExternalIdentity{}, ErrAuthorization
	}
	identity.ExternalTenantID = strings.TrimSpace(identity.ExternalTenantID)
	if identity.ExternalTenantID == "" {
		identity.ExternalTenantID = strings.TrimSpace(identity.Issuer)
	}
	if runtime.externalTenantID != "" && identity.ExternalTenantID != runtime.externalTenantID {
		return ExternalIdentity{}, ErrAuthorization
	}
	return identity, nil
}

func (s *service) finishLogin(ctx context.Context, callback OAuthCallback, tx authorizationTransaction, verifier string, runtime providerRuntime) (LoginOutcome, error) {
	identity, err := s.exchangeLoginIdentity(ctx, callback, tx, verifier, runtime)
	if err != nil {
		return LoginOutcome{}, err
	}
	var outcome LoginOutcome
	if issuer, ok := s.issuer.(PolicyLoginIssuer); ok {
		outcome, err = issuer.IssueExternalLoginWithPolicy(ctx, identity, LoginPolicy{OrganizationID: tx.OrganizationID, ConnectionID: runtime.connectionID, ExternalTenantID: runtime.externalTenantID, AutoProvision: runtime.autoProvision})
	} else {
		outcome, err = s.issuer.IssueExternalLogin(ctx, identity)
	}
	if err != nil {
		return LoginOutcome{}, err
	}
	outcome.ReturnTo = tx.ReturnTo
	return outcome, nil
}

func (s *service) finishIdentityLink(ctx context.Context, callback OAuthCallback, tx authorizationTransaction, verifier string, runtime providerRuntime) (IdentityLinkOutcome, error) {
	if strings.TrimSpace(tx.OwnerUserID) == "" || len(tx.BrowserProofHash) != sha256.Size || callback.BrowserProof == "" {
		return IdentityLinkOutcome{}, ErrAuthorizationExpired
	}
	proofHash := sha256.Sum256([]byte(callback.BrowserProof))
	if subtle.ConstantTimeCompare(proofHash[:], tx.BrowserProofHash) != 1 {
		return IdentityLinkOutcome{}, ErrAuthorizationExpired
	}
	identity, err := s.exchangeLoginIdentity(ctx, callback, tx, verifier, runtime)
	if err != nil {
		return IdentityLinkOutcome{}, err
	}
	linker, ok := s.issuer.(ExternalIdentityLinker)
	if !ok {
		return IdentityLinkOutcome{}, ErrProviderUnavailable
	}
	if err := linker.LinkExternalIdentity(ctx, identity, LinkIdentityPolicy{
		OrganizationID: tx.OrganizationID, ConnectionID: runtime.connectionID,
		ExternalTenantID: runtime.externalTenantID, UserID: tx.OwnerUserID,
	}); err != nil {
		return IdentityLinkOutcome{}, err
	}
	return IdentityLinkOutcome{OrganizationID: tx.OrganizationID, Provider: tx.Provider, UserID: tx.OwnerUserID, ReturnTo: tx.ReturnTo}, nil
}

func (s *service) consume(ctx context.Context, purpose Purpose, callback OAuthCallback) (authorizationTransaction, string, providerRuntime, error) {
	if strings.TrimSpace(callback.State) == "" {
		return authorizationTransaction{}, "", providerRuntime{}, ErrAuthorization
	}
	stateHash := sha256.Sum256([]byte(callback.State))
	tx, err := s.repository.ConsumeAuthorization(ctx, stateHash[:], s.now())
	if err != nil {
		return authorizationTransaction{}, "", providerRuntime{}, err
	}
	if !validPurpose(tx.Purpose) || purpose != "" && tx.Purpose != purpose || callback.Provider != "" && normalizeProvider(callback.Provider) != tx.Provider {
		return tx, "", providerRuntime{}, ErrAuthorization
	}
	if strings.TrimSpace(callback.Error) == "access_denied" {
		return tx, "", providerRuntime{}, ErrAuthorizationDenied
	}
	if strings.TrimSpace(callback.Code) == "" || strings.TrimSpace(callback.Error) != "" {
		return tx, "", providerRuntime{}, ErrAuthorization
	}
	runtime, ok := s.provider(ctx, tx.OrganizationID, tx.Provider, tx.Purpose)
	if !ok {
		return tx, "", providerRuntime{}, ErrAuthorization
	}
	if runtime.revision != tx.ProviderRevision {
		return tx, "", providerRuntime{}, ErrAuthorizationExpired
	}
	if runtime.managed && s.consoleBaseURL != nil {
		base, resolveErr := s.consoleBaseURL(ctx)
		if resolveErr != nil {
			return tx, "", providerRuntime{}, resolveErr
		}
		current := providerCallbacks(ProviderConfig{ID: tx.Provider, PublicBaseURL: base}).LoginCallbackURL
		if !validConsoleOrigin(base) || tx.RedirectURI == "" || tx.RedirectURI != current {
			return tx, "", providerRuntime{}, ErrAuthorizationExpired
		}
		runtime.provider = providerWithRedirect(runtime.provider, tx.RedirectURI)
	}
	bytes, err := s.unwrap(ctx, tx.Verifier, []byte("enterpriseconnector:oauth:"+tx.ID))
	if err != nil {
		return tx, "", providerRuntime{}, err
	}
	return tx, string(bytes), runtime, nil
}

func (s *service) wrap(ctx context.Context, plaintext, aad []byte) (tokenEnvelope, error) {
	ciphertext, err := s.cipher.Wrap(ctx, plaintext, aad)
	if err != nil {
		return tokenEnvelope{}, err
	}
	return tokenEnvelope{KeyVersion: s.cipher.Version(), Ciphertext: ciphertext}, nil
}

func (s *service) unwrap(ctx context.Context, value tokenEnvelope, aad []byte) ([]byte, error) {
	if value.KeyVersion == "" || value.Ciphertext == "" {
		return nil, ErrAuthorization
	}
	return s.cipher.Unwrap(ctx, value.KeyVersion, value.Ciphertext, aad)
}

func (s *service) provider(ctx context.Context, organizationID, id string, purpose Purpose) (providerRuntime, bool) {
	organizationID = normalizeOrganizationID(organizationID)
	if s.bindingGuard != nil && s.bindingGuard.CanUseOrganization(ctx, organizationID) != nil {
		return providerRuntime{}, false
	}
	policy, err := s.repository.GetOrganizationIMPolicy(ctx, normalizeOrganizationID(organizationID))
	s.providerMu.RLock()
	defer s.providerMu.RUnlock()
	runtime, ok := s.providers[providerConfigKey(organizationID, id)]
	if err != nil {
		if !errors.Is(err, ErrNotFound) || !ok || (runtime.managed && isIdentityAuthPurpose(purpose)) {
			return providerRuntime{}, false
		}
	} else if isIdentityAuthPurpose(purpose) && normalizeProvider(policy.ActiveProvider) != normalizeProvider(id) {
		return providerRuntime{}, false
	}
	if !ok || runtime.provider == nil || isIdentityAuthPurpose(purpose) && !runtime.loginEnabled || purpose == PurposeContentGrant && !runtime.contentEnabled {
		return providerRuntime{}, false
	}
	return runtime, true
}

func isIdentityAuthPurpose(purpose Purpose) bool {
	return purpose == PurposeLogin || purpose == PurposeIdentityLink
}

func validPurpose(purpose Purpose) bool {
	return isIdentityAuthPurpose(purpose) || purpose == PurposeContentGrant
}

func (s *service) ProviderLoginScope(_ context.Context, organizationID, id string) (string, bool) {
	organizationID = normalizeOrganizationID(organizationID)
	id = normalizeProvider(id)
	s.providerMu.RLock()
	defer s.providerMu.RUnlock()
	runtime, ok := s.providers[providerConfigKey(organizationID, id)]
	if !ok {
		return "", false
	}
	return strings.TrimSpace(runtime.externalTenantID), runtime.loginEnabled
}

func providerWithRedirect(provider Provider, redirect string) Provider {
	switch value := provider.(type) {
	case *LarkAdapter:
		copy := *value
		copy.config.RedirectURL = redirect
		return &copy
	case *SlackAdapter:
		copy := *value
		copy.config.RedirectURL = redirect
		return &copy
	case *DingTalkAdapter:
		copy := *value
		copy.config.RedirectURL = redirect
		return &copy
	case *WeComAdapter:
		copy := *value
		copy.config.RedirectURL = redirect
		return &copy
	default:
		return provider
	}
}

type redirectURIPublic interface{ RedirectURI(Purpose) string }

func providerRedirectURI(provider Provider, purpose Purpose) string {
	if configured, ok := provider.(redirectURIPublic); ok {
		return configured.RedirectURI(purpose)
	}
	return ""
}

func safeReturnTo(value string) bool {
	return value == "" || strings.HasPrefix(value, "/") && !strings.HasPrefix(value, "//") && !strings.ContainsAny(value, "\r\n")
}
func codeChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}
func randomText(bytes int) (string, error) {
	data := make([]byte, bytes)
	if _, err := rand.Read(data); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(data), nil
}
func newID(prefix string) (string, error) {
	raw, err := randomText(18)
	if err != nil {
		return "", err
	}
	return prefix + raw, nil
}
func mustID(newFn func(string) (string, error), prefix string) string {
	id, err := newFn(prefix)
	if err != nil {
		return fmt.Sprintf("%sfailed", prefix)
	}
	return id
}
