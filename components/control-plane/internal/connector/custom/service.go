package customconnector

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/url"
	"regexp"
	"strings"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

const authorizationTTL = 10 * time.Minute

var (
	idPattern          = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)
	environmentPattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]{2,127}$`)
)

type Config struct {
	Repository           Repository
	Cipher               SecretCipher
	Exchanger            OAuthExchanger
	PublicBaseURL        string
	ResolvePublicBaseURL func(context.Context) (string, error)
	Now                  func() time.Time
}

type service struct {
	repository           Repository
	cipher               SecretCipher
	exchanger            OAuthExchanger
	publicBaseURL        string
	resolvePublicBaseURL func(context.Context) (string, error)
	now                  func() time.Time
}

func New(config Config) (Service, error) {
	if config.Repository == nil || config.Cipher == nil || strings.TrimSpace(config.Cipher.Version()) == "" || config.Exchanger == nil {
		return nil, ErrInvalid
	}
	publicBaseURL := strings.TrimRight(strings.TrimSpace(config.PublicBaseURL), "/")
	if publicBaseURL != "" && !validPublicBaseURL(publicBaseURL) {
		return nil, ErrInvalid
	}
	now := config.Now
	if now == nil {
		now = time.Now
	}
	return &service{repository: config.Repository, cipher: config.Cipher, exchanger: config.Exchanger, publicBaseURL: publicBaseURL, resolvePublicBaseURL: config.ResolvePublicBaseURL, now: func() time.Time { return now().UTC() }}, nil
}

// validPublicBaseURL 只接受不带路径的源地址。只有回环主机可以用 http，其他主机必须用 https。
func validPublicBaseURL(raw string) bool {
	parsed, err := url.Parse(raw)
	if err != nil || !isBareOrigin(parsed) {
		return false
	}
	return parsed.Scheme == "https" || (parsed.Scheme == "http" && isLoopbackHost(parsed.Hostname()))
}

func isBareOrigin(parsed *url.URL) bool {
	return parsed.Host != "" && parsed.User == nil && parsed.RawQuery == "" && parsed.Fragment == "" && parsed.Path == ""
}

func isLoopbackHost(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

func (s *service) List(ctx context.Context, principal identity.Principal, workspaceID string) ([]Connector, error) {
	return s.list(ctx, principal, workspaceID, false)
}

func (s *service) ListAdmin(ctx context.Context, principal identity.Principal, workspaceID string) ([]Connector, error) {
	if !principal.HasRole(identity.RoleSystemAdmin) {
		return nil, ErrForbidden
	}
	return s.list(ctx, principal, workspaceID, true)
}

func (s *service) list(ctx context.Context, principal identity.Principal, workspaceID string, includeHidden bool) ([]Connector, error) {
	workspaceID = strings.TrimSpace(workspaceID)
	if principal.SubjectID == "" || !principal.CanAccessWorkspace(workspaceID) {
		return nil, ErrForbidden
	}
	records, err := s.repository.ListConnectors(ctx, workspaceID, includeHidden)
	if err != nil {
		return nil, err
	}
	callback, err := s.callbackURL(ctx)
	if err != nil {
		return nil, err
	}
	values := make([]Connector, 0, len(records))
	for _, record := range records {
		values = append(values, publicConnector(record, callback))
	}
	return values, nil
}

func (s *service) Save(ctx context.Context, principal identity.Principal, request SaveRequest) (Connector, error) {
	value := normalizeConnector(request.Connector)
	if !principal.HasRole(identity.RoleSystemAdmin) || !principal.CanAccessWorkspace(value.WorkspaceID) {
		return Connector{}, ErrForbidden
	}
	callback, err := s.callbackURL(ctx)
	if err != nil {
		return Connector{}, err
	}
	if callback == "" || validateConnector(value) != nil {
		return Connector{}, ErrInvalid
	}
	var wrapped *tokenEnvelope
	if request.ClientSecret != nil {
		secret := strings.TrimSpace(*request.ClientSecret)
		if secret == "" || len(secret) > 64<<10 || strings.ContainsAny(secret, "\x00\r\n") {
			return Connector{}, ErrInvalid
		}
		ciphertext, err := s.cipher.Wrap(ctx, []byte(secret), connectorAAD(value.WorkspaceID, value.ID))
		if err != nil {
			return Connector{}, ErrSecretUnavailable
		}
		wrapped = &tokenEnvelope{KeyVersion: s.cipher.Version(), Ciphertext: ciphertext}
	}
	if request.ExpectedRevision == 0 && wrapped == nil {
		return Connector{}, ErrInvalid
	}
	value.UpdatedBy, value.UpdatedAt = principal.SubjectID, s.now()
	record, err := s.repository.SaveConnector(ctx, connectorRecord{Connector: value}, wrapped, request.ExpectedRevision)
	if err != nil {
		return Connector{}, err
	}
	return publicConnector(record, callback), nil
}

func (s *service) Delete(ctx context.Context, principal identity.Principal, request DeleteRequest) error {
	request.WorkspaceID, request.ConnectorID = strings.TrimSpace(request.WorkspaceID), strings.TrimSpace(request.ConnectorID)
	if !principal.HasRole(identity.RoleSystemAdmin) || !principal.CanAccessWorkspace(request.WorkspaceID) {
		return ErrForbidden
	}
	if !idPattern.MatchString(request.ConnectorID) || request.ExpectedRevision == 0 {
		return ErrInvalid
	}
	return s.repository.DeleteConnector(ctx, request.WorkspaceID, request.ConnectorID, request.ExpectedRevision)
}

func (s *service) Begin(ctx context.Context, principal identity.Principal, request BeginRequest) (AuthorizationRedirect, error) {
	request.WorkspaceID, request.ConnectorID, request.ReturnTo = strings.TrimSpace(request.WorkspaceID), strings.TrimSpace(request.ConnectorID), strings.TrimSpace(request.ReturnTo)
	if principal.SubjectID == "" || !principal.CanAccessWorkspace(request.WorkspaceID) {
		return AuthorizationRedirect{}, ErrForbidden
	}
	callback, err := s.callbackURL(ctx)
	if err != nil {
		return AuthorizationRedirect{}, err
	}
	if callback == "" || !idPattern.MatchString(request.ConnectorID) || !safeReturnTo(request.ReturnTo) {
		return AuthorizationRedirect{}, ErrInvalid
	}
	record, err := s.repository.GetConnector(ctx, request.WorkspaceID, request.ConnectorID)
	if err != nil {
		return AuthorizationRedirect{}, err
	}
	if !record.Exposed || record.Secret.Ciphertext == "" {
		return AuthorizationRedirect{}, ErrSecretUnavailable
	}
	state, err := randomText(32)
	if err != nil {
		return AuthorizationRedirect{}, err
	}
	verifier, err := randomText(48)
	if err != nil {
		return AuthorizationRedirect{}, err
	}
	id, err := randomText(18)
	if err != nil {
		return AuthorizationRedirect{}, err
	}
	wrapped, err := s.cipher.Wrap(ctx, []byte(verifier), authorizationAAD(id))
	if err != nil {
		return AuthorizationRedirect{}, ErrSecretUnavailable
	}
	now := s.now()
	stateHash := sha256.Sum256([]byte(state))
	tx := authorizationTransaction{ID: id, StateHash: stateHash[:], Verifier: tokenEnvelope{KeyVersion: s.cipher.Version(), Ciphertext: wrapped}, WorkspaceID: request.WorkspaceID, ConnectorID: request.ConnectorID, ConnectorRevision: record.Revision, OwnerUserID: principal.SubjectID, ReturnTo: request.ReturnTo, RedirectURI: callback, CreatedAt: now, ExpiresAt: now.Add(authorizationTTL)}
	if err = s.repository.CreateAuthorization(ctx, tx); err != nil {
		return AuthorizationRedirect{}, err
	}
	endpoint, err := authorizationURL(record.Connector, state, verifier, callback)
	if err != nil {
		return AuthorizationRedirect{}, err
	}
	return AuthorizationRedirect{URL: endpoint, ExpiresAt: tx.ExpiresAt}, nil
}

func (s *service) Finish(ctx context.Context, callback OAuthCallback) (FinishOutcome, error) {
	if strings.TrimSpace(callback.Error) != "" || strings.TrimSpace(callback.State) == "" || strings.TrimSpace(callback.Code) == "" {
		return FinishOutcome{}, ErrAuthorization
	}
	stateHash := sha256.Sum256([]byte(strings.TrimSpace(callback.State)))
	tx, err := s.repository.ConsumeAuthorization(ctx, stateHash[:], s.now())
	if err != nil {
		return FinishOutcome{}, ErrAuthorization
	}
	record, err := s.repository.GetConnector(ctx, tx.WorkspaceID, tx.ConnectorID)
	if err != nil || record.Revision != tx.ConnectorRevision || !record.Exposed {
		return FinishOutcome{}, ErrAuthorization
	}
	verifier, err := s.cipher.Unwrap(ctx, tx.Verifier.KeyVersion, tx.Verifier.Ciphertext, authorizationAAD(tx.ID))
	if err != nil {
		return FinishOutcome{}, ErrSecretUnavailable
	}
	clientSecret, err := s.cipher.Unwrap(ctx, record.Secret.KeyVersion, record.Secret.Ciphertext, connectorAAD(record.WorkspaceID, record.ID))
	if err != nil {
		return FinishOutcome{}, ErrSecretUnavailable
	}
	if tx.RedirectURI == "" {
		clear(clientSecret)
		clear(verifier)
		return FinishOutcome{}, ErrAuthorization
	}
	grant, err := s.exchanger.Exchange(ctx, record.Connector, string(clientSecret), strings.TrimSpace(callback.Code), string(verifier), tx.RedirectURI)
	clear(clientSecret)
	clear(verifier)
	if err != nil || strings.TrimSpace(grant.AccessToken) == "" {
		return FinishOutcome{}, ErrProvider
	}
	return s.finishAuthorization(ctx, tx, record, grant)
}

// finishAuthorization 不采纳换取 token 期间产生的新版本，撤权或重授权必须赢过旧回调。
func (s *service) finishAuthorization(ctx context.Context, tx authorizationTransaction, record connectorRecord, grant TokenGrant) (FinishOutcome, error) {
	latest, err := s.repository.GetConnector(ctx, tx.WorkspaceID, tx.ConnectorID)
	if err != nil || latest.Revision != tx.ConnectorRevision || !latest.Exposed {
		return FinishOutcome{}, ErrAuthorization
	}
	grant.Scopes = normalizeScopes(grant.Scopes)
	if len(grant.Scopes) == 0 {
		grant.Scopes = cloneStrings(record.Scopes)
	}
	payload, err := json.Marshal(grant)
	if err != nil {
		return FinishOutcome{}, err
	}
	expected := tx.AuthorizationRevision
	revision := expected + 1
	ciphertext, err := s.cipher.Wrap(ctx, payload, credentialAAD(tx.OwnerUserID, tx.WorkspaceID, tx.ConnectorID, revision))
	clear(payload)
	if err != nil {
		return FinishOutcome{}, ErrSecretUnavailable
	}
	updated := s.now()
	_, err = s.repository.SaveAuthorization(ctx, authorizationRecord{AuthorizationStatus: AuthorizationStatus{ConnectorID: tx.ConnectorID, WorkspaceID: tx.WorkspaceID, Name: record.Name, EnvironmentName: record.EnvironmentName, Configured: true, GrantedScopes: cloneStrings(grant.Scopes), ExpiresAt: cloneTime(grant.ExpiresAt), UpdatedAt: &updated}, OwnerUserID: tx.OwnerUserID, Token: tokenEnvelope{KeyVersion: s.cipher.Version(), Ciphertext: ciphertext}}, expected)
	if err != nil {
		return FinishOutcome{}, err
	}
	return FinishOutcome{
		WorkspaceID: tx.WorkspaceID,
		ConnectorID: tx.ConnectorID,
		OwnerUserID: tx.OwnerUserID,
		Revision:    revision,
		ReturnTo:    tx.ReturnTo,
	}, nil
}

func (s *service) Status(ctx context.Context, principal identity.Principal, workspaceID string) ([]AuthorizationStatus, error) {
	workspaceID = strings.TrimSpace(workspaceID)
	if principal.SubjectID == "" || !principal.CanAccessWorkspace(workspaceID) {
		return nil, ErrForbidden
	}
	records, err := s.repository.ListAuthorizations(ctx, principal.SubjectID, workspaceID)
	if err != nil {
		return nil, err
	}
	values := make([]AuthorizationStatus, 0, len(records))
	for _, record := range records {
		values = append(values, cloneStatus(record.AuthorizationStatus))
	}
	return values, nil
}

func (s *service) Revoke(ctx context.Context, principal identity.Principal, workspaceID, connectorID string, expected uint64) (AuthorizationStatus, error) {
	workspaceID, connectorID = strings.TrimSpace(workspaceID), strings.TrimSpace(connectorID)
	if principal.SubjectID == "" || !principal.CanAccessWorkspace(workspaceID) {
		return AuthorizationStatus{}, ErrForbidden
	}
	if !idPattern.MatchString(connectorID) || expected == 0 {
		return AuthorizationStatus{}, ErrInvalid
	}
	record, err := s.repository.RevokeAuthorization(ctx, principal.SubjectID, workspaceID, connectorID, expected, s.now())
	if err != nil {
		return AuthorizationStatus{}, err
	}
	return cloneStatus(record.AuthorizationStatus), nil
}

func (s *service) unwrapGrant(ctx context.Context, authorization authorizationRecord) (TokenGrant, error) {
	payload, err := s.cipher.Unwrap(ctx, authorization.Token.KeyVersion, authorization.Token.Ciphertext, credentialAAD(authorization.OwnerUserID, authorization.WorkspaceID, authorization.ConnectorID, authorization.Revision))
	if err != nil {
		return TokenGrant{}, ErrSecretUnavailable
	}
	defer clear(payload)
	var grant TokenGrant
	if json.Unmarshal(payload, &grant) != nil || strings.TrimSpace(grant.AccessToken) == "" {
		return TokenGrant{}, ErrSecretUnavailable
	}
	return grant, nil
}

func (s *service) refresh(ctx context.Context, connector connectorRecord, authorization authorizationRecord, current TokenGrant) (_ TokenGrant, resultErr error) {
	if strings.TrimSpace(current.RefreshToken) == "" {
		return TokenGrant{}, ErrAuthorization
	}
	secret, err := s.cipher.Unwrap(ctx, connector.Secret.KeyVersion, connector.Secret.Ciphertext, connectorAAD(connector.WorkspaceID, connector.ID))
	if err != nil {
		return TokenGrant{}, ErrSecretUnavailable
	}
	defer clear(secret)
	if err = s.claimRefresh(ctx, authorization); err != nil {
		return TokenGrant{}, err
	}
	defer func() {
		if resultErr != nil {
			s.abortRefresh(ctx, authorization)
		}
	}()
	return s.refreshClaimed(ctx, connector, authorization, current, string(secret))
}

func (s *service) refreshClaimed(ctx context.Context, connector connectorRecord, authorization authorizationRecord, current TokenGrant, secret string) (TokenGrant, error) {
	callback, err := s.callbackURL(ctx)
	if err != nil {
		return TokenGrant{}, err
	}
	if callback == "" {
		return TokenGrant{}, ErrInvalid
	}
	grant, err := s.exchanger.Refresh(ctx, connector.Connector, secret, current.RefreshToken, callback)
	if err != nil || strings.TrimSpace(grant.AccessToken) == "" {
		return TokenGrant{}, ErrProvider
	}
	latest, err := s.repository.GetConnector(ctx, connector.WorkspaceID, connector.ID)
	if err != nil || latest.Revision != connector.Revision || !latest.Exposed {
		return TokenGrant{}, ErrAuthorization
	}
	if grant.RefreshToken == "" {
		grant.RefreshToken = current.RefreshToken
	}
	if len(grant.Scopes) == 0 {
		grant.Scopes = cloneStrings(current.Scopes)
	}
	payload, _ := json.Marshal(grant)
	nextRevision := authorization.Revision + 1
	ciphertext, err := s.cipher.Wrap(ctx, payload, credentialAAD(authorization.OwnerUserID, authorization.WorkspaceID, authorization.ConnectorID, nextRevision))
	clear(payload)
	if err != nil {
		return TokenGrant{}, ErrSecretUnavailable
	}
	updated := s.now()
	_, err = s.repository.SaveAuthorization(ctx, authorizationRecord{AuthorizationStatus: AuthorizationStatus{ConnectorID: authorization.ConnectorID, WorkspaceID: authorization.WorkspaceID, Name: connector.Name, EnvironmentName: connector.EnvironmentName, Configured: true, GrantedScopes: cloneStrings(grant.Scopes), ExpiresAt: cloneTime(grant.ExpiresAt), UpdatedAt: &updated}, OwnerUserID: authorization.OwnerUserID, Token: tokenEnvelope{KeyVersion: s.cipher.Version(), Ciphertext: ciphertext}}, authorization.Revision)
	if err != nil {
		return TokenGrant{}, err
	}
	return grant, nil
}
