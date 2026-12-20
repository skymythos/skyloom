package oidcprovider

import (
	"context"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"slices"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	jose "github.com/go-jose/go-jose/v4"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/zitadel/oidc/v3/pkg/oidc"
	"github.com/zitadel/oidc/v3/pkg/op"
)

var errMissing = errors.New("OIDC transaction unavailable")

func missing(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return errMissing
	}
	return err
}

type storage struct {
	pool       *pgxpool.Pool
	identities *identity.Service
	config     Config
	key        *rsa.PrivateKey
}
type authRequest struct {
	ID           string
	Request      oidc.AuthRequest
	Subject      string
	AuthTime     time.Time
	RequireLogin bool
	SessionHash  string
}

func (r *authRequest) GetID() string          { return r.ID }
func (r *authRequest) GetACR() string         { return "" }
func (r *authRequest) GetAMR() []string       { return nil }
func (r *authRequest) GetAudience() []string  { return []string{r.Request.ClientID} }
func (r *authRequest) GetAuthTime() time.Time { return r.AuthTime }
func (r *authRequest) GetClientID() string    { return r.Request.ClientID }
func (r *authRequest) GetCodeChallenge() *oidc.CodeChallenge {
	return &oidc.CodeChallenge{Challenge: r.Request.CodeChallenge, Method: r.Request.CodeChallengeMethod}
}
func (r *authRequest) GetNonce() string                   { return r.Request.Nonce }
func (r *authRequest) GetRedirectURI() string             { return r.Request.RedirectURI }
func (r *authRequest) GetResponseType() oidc.ResponseType { return r.Request.ResponseType }
func (r *authRequest) GetResponseMode() oidc.ResponseMode { return r.Request.ResponseMode }
func (r *authRequest) GetScopes() []string                { return r.Request.Scopes }
func (r *authRequest) GetState() string                   { return r.Request.State }
func (r *authRequest) GetSubject() string                 { return r.Subject }
func (r *authRequest) Done() bool                         { return r.Subject != "" && !r.AuthTime.IsZero() }

func (s *storage) CreateAuthRequest(ctx context.Context, request *oidc.AuthRequest, _ string) (op.AuthRequest, error) {
	if err := validateRequest(request); err != nil {
		return nil, err
	}
	browser, _ := ctx.Value(browserContextKey{}).(browserContext)
	principal, ok := principalFrom(ctx)
	requireLogin := requiresReauthentication(request, browser.authTime)
	if (!ok || requireLogin) && slices.Contains(request.Prompt, oidc.PromptNone) {
		return nil, oidc.ErrLoginRequired()
	}
	id, err := randomID()
	if err != nil {
		return nil, err
	}
	result := &authRequest{ID: id, Request: *request, RequireLogin: requireLogin, SessionHash: browser.sessionHash}
	if ok && !requireLogin {
		result.Subject = principal.SubjectID
		result.AuthTime = browser.authTime
	}
	return result, s.putRequest(ctx, result, bindingFrom(ctx))
}

func validateRequest(request *oidc.AuthRequest) error {
	if request.CodeChallengeMethod != oidc.CodeChallengeMethodS256 || len(request.CodeChallenge) != 43 || request.State == "" || request.Nonce == "" {
		return oidc.ErrInvalidRequest().WithDescription("state, nonce and S256 PKCE required")
	}
	for _, scope := range request.Scopes {
		if !(Client{}).IsScopeAllowed(scope) {
			return oidc.ErrInvalidScope()
		}
	}
	return validatePrompts(request.Prompt)
}

func validatePrompts(prompts []string) error {
	for _, prompt := range prompts {
		if prompt != oidc.PromptNone && prompt != oidc.PromptLogin {
			return oidc.ErrInteractionRequired().WithDescription("requested account selection or consent is not supported")
		}
	}
	return nil
}

func requiresReauthentication(request *oidc.AuthRequest, authTime time.Time) bool {
	if slices.Contains(request.Prompt, oidc.PromptLogin) {
		return true
	}
	if request.MaxAge == nil {
		return false
	}
	elapsed := uint64(max(time.Since(authTime)/time.Second, 0))
	return *request.MaxAge == 0 || elapsed > uint64(*request.MaxAge)
}

func (s *storage) AuthRequestByID(ctx context.Context, id string) (op.AuthRequest, error) {
	request, err := s.requestByID(ctx, id)
	if err != nil {
		return nil, err
	}
	principal, ok := principalFrom(ctx)
	if !ok || principal.SubjectID != request.Subject {
		return nil, oidc.ErrLoginRequired()
	}
	if _, err = s.currentPrincipal(ctx, request.Subject); err != nil {
		return nil, err
	}
	return request, nil
}
func (s *storage) AuthRequestByCode(ctx context.Context, code string) (op.AuthRequest, error) {
	return s.consumeCode(ctx, code)
}
func (s *storage) SaveAuthCode(ctx context.Context, id, code string) error {
	result, err := s.pool.Exec(ctx, `UPDATE oidc_provider_requests SET code_hash=$1,issued=TRUE,expires_at=now()+interval '90 seconds' WHERE id=$2 AND issuer=$3 AND binding=$4 AND issued=FALSE AND expires_at>now()`, digest(code), id, s.config.Issuer, bindingFrom(ctx))
	if err == nil && result.RowsAffected() != 1 {
		return errMissing
	}
	return err
}
func (s *storage) DeleteAuthRequest(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM oidc_provider_requests WHERE id=$1 AND issuer=$2`, id, s.config.Issuer)
	return err
}
func (s *storage) CreateAccessToken(ctx context.Context, request op.TokenRequest) (string, time.Time, error) {
	if _, err := s.currentPrincipal(ctx, request.GetSubject()); err != nil {
		return "", time.Time{}, err
	}
	id, err := randomID()
	if err != nil {
		return "", time.Time{}, err
	}
	expiration := time.Now().Add(5 * time.Minute)
	scopes, err := json.Marshal(request.GetScopes())
	if err != nil {
		return "", time.Time{}, err
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO oidc_provider_tokens(id,issuer,subject,client_id,scopes,expires_at) VALUES($1,$2,$3,$4,$5,$6)`, id, s.config.Issuer, request.GetSubject(), request.GetAudience()[0], scopes, expiration)
	return id, expiration, err
}
func (s *storage) CreateAccessAndRefreshTokens(context.Context, op.TokenRequest, string) (string, string, time.Time, error) {
	return "", "", time.Time{}, oidc.ErrUnsupportedGrantType()
}
func (s *storage) TokenRequestByRefreshToken(context.Context, string) (op.RefreshTokenRequest, error) {
	return nil, op.ErrInvalidRefreshToken
}
func (s *storage) GetRefreshTokenInfo(context.Context, string, string) (string, string, error) {
	return "", "", op.ErrInvalidRefreshToken
}
func (s *storage) TerminateSession(context.Context, string, string) error {
	return oidc.ErrRequestNotSupported()
}
func (s *storage) RevokeToken(ctx context.Context, id, subject, client string) *oidc.Error {
	_, err := s.pool.Exec(ctx, `DELETE FROM oidc_provider_tokens WHERE issuer=$1 AND id=$2 AND subject=$3 AND client_id=$4`, s.config.Issuer, id, subject, client)
	if err != nil {
		return oidc.ErrServerError()
	}
	return nil
}
func (s *storage) Health(ctx context.Context) error { return s.pool.Ping(ctx) }

func (s *storage) GetClientByClientID(_ context.Context, id string) (op.Client, error) {
	for _, client := range s.config.Clients {
		if client.ID == id {
			client.allowHTTP = s.config.AllowHTTP
			return client, nil
		}
	}
	return nil, errors.New("unknown OIDC client")
}
func (s *storage) AuthorizeClientIDSecret(ctx context.Context, id, secret string) error {
	registered, err := s.GetClientByClientID(ctx, id)
	if err != nil || !registered.(Client).accepts(secret) {
		return errors.New("invalid OIDC client credentials")
	}
	return nil
}
func (s *storage) GetKeyByIDAndClientID(context.Context, string, string) (*jose.JSONWebKey, error) {
	return nil, oidc.ErrRequestNotSupported()
}
func (s *storage) ValidateJWTProfileScopes(context.Context, string, []string) ([]string, error) {
	return nil, oidc.ErrUnsupportedGrantType()
}

var _ op.Storage = (*storage)(nil)
