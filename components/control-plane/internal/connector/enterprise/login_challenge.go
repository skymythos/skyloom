package enterpriseconnector

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"net/url"
	"strings"
	"time"
)

// LoginChallengeOAuth is deliberately limited to the existing browser OAuth
// flow. It lets a desktop challenge reuse the normal provider configuration,
// PKCE transaction and identity issuer without changing their HTTP handlers.
type LoginChallengeOAuth interface {
	BeginLogin(context.Context, BeginLoginRequest) (AuthorizationRedirect, error)
	FinishLogin(context.Context, OAuthCallback) (LoginOutcome, error)
}

type LoginChallengeState string

const (
	LoginChallengePending    LoginChallengeState = "pending"
	LoginChallengeAuthorized LoginChallengeState = "authorized"
	LoginChallengeCanceled   LoginChallengeState = "canceled"
	LoginChallengeCompleted  LoginChallengeState = "completed"
	LoginChallengeExpired    LoginChallengeState = "expired"
)

// LoginChallengeCreateRequest contains the desktop-browser proof. BrowserNonce
// is never persisted or returned; repositories retain only its SHA-256 hash.
type LoginChallengeCreateRequest struct {
	BrowserNonce   string
	OrganizationID string
	Provider       string
	ReturnTo       string
}

type LoginChallengeCreated struct {
	ID               string    `json:"id"`
	AuthorizationURL string    `json:"authorizationUrl"`
	ExpiresAt        time.Time `json:"expiresAt"`
}

// LoginChallengeStatus intentionally has no identity, token, or OAuth fields.
// A polling desktop may learn progress, but only Complete can receive a result.
type LoginChallengeStatus struct {
	ID        string              `json:"id"`
	State     LoginChallengeState `json:"state"`
	ExpiresAt time.Time           `json:"expiresAt"`
}

type LoginChallengeAuthorizeRequest struct {
	ID       string
	Callback OAuthCallback
}

type LoginChallengeBrowserRequest struct {
	ID           string
	BrowserNonce string
}

type LoginChallengeService interface {
	Create(context.Context, LoginChallengeCreateRequest) (LoginChallengeCreated, error)
	Authorize(context.Context, LoginChallengeAuthorizeRequest) (LoginChallengeStatus, error)
	Status(context.Context, LoginChallengeBrowserRequest) (LoginChallengeStatus, error)
	Complete(context.Context, LoginChallengeBrowserRequest) (LoginOutcome, error)
	Cancel(context.Context, LoginChallengeBrowserRequest) (LoginChallengeStatus, error)
}

// LoginChallengeRepository provides the persistence boundary needed for a
// multi-process control-plane. Authorize, Complete and Cancel are compare-and-
// swap operations, not read/modify/write sequences.
type LoginChallengeRepository interface {
	CreateLoginChallenge(context.Context, loginChallengeRecord) error
	GetLoginChallenge(context.Context, string) (loginChallengeRecord, error)
	FindLoginChallengeByOAuthStateHash(context.Context, []byte) (loginChallengeRecord, error)
	AuthorizeLoginChallenge(context.Context, string, []byte, loginChallengeOutcome, time.Time) (loginChallengeRecord, error)
	CompleteLoginChallenge(context.Context, string, []byte, time.Time) (loginChallengeRecord, error)
	CancelLoginChallenge(context.Context, string, []byte, time.Time) (loginChallengeRecord, error)
}

type LoginChallengeConfig struct {
	Repository LoginChallengeRepository
	OAuth      LoginChallengeOAuth
	Cipher     SecretCipher
	Now        func() time.Time
}

type loginChallengeService struct {
	repository LoginChallengeRepository
	oauth      LoginChallengeOAuth
	cipher     SecretCipher
	now        func() time.Time
}

const loginChallengeTTL = 10 * time.Minute

func NewLoginChallengeService(config LoginChallengeConfig) (LoginChallengeService, error) {
	if config.Repository == nil || config.OAuth == nil || config.Cipher == nil || strings.TrimSpace(config.Cipher.Version()) == "" {
		return nil, ErrInvalid
	}
	if config.Now == nil {
		config.Now = func() time.Time { return time.Now().UTC() }
	}
	return &loginChallengeService{repository: config.Repository, oauth: config.OAuth, cipher: config.Cipher, now: config.Now}, nil
}

func (s *loginChallengeService) Create(ctx context.Context, request LoginChallengeCreateRequest) (LoginChallengeCreated, error) {
	nonce := strings.TrimSpace(request.BrowserNonce)
	if nonce == "" {
		return LoginChallengeCreated{}, ErrInvalid
	}
	redirect, err := s.oauth.BeginLogin(ctx, BeginLoginRequest{OrganizationID: request.OrganizationID, Provider: request.Provider, ReturnTo: request.ReturnTo})
	if err != nil {
		return LoginChallengeCreated{}, err
	}
	stateHash, err := oauthStateHash(redirect.URL)
	if err != nil {
		return LoginChallengeCreated{}, err
	}
	id, err := newID("login-challenge-")
	if err != nil {
		return LoginChallengeCreated{}, err
	}
	now := s.now().UTC()
	nonceHash := sha256.Sum256([]byte(nonce))
	record := loginChallengeRecord{ID: id, BrowserNonceHash: nonceHash[:], OAuthStateHash: stateHash, State: LoginChallengePending, CreatedAt: now, ExpiresAt: now.Add(loginChallengeTTL)}
	if err = s.repository.CreateLoginChallenge(ctx, record); err != nil {
		return LoginChallengeCreated{}, err
	}
	return LoginChallengeCreated{ID: record.ID, AuthorizationURL: redirect.URL, ExpiresAt: record.ExpiresAt}, nil
}

func (s *loginChallengeService) Authorize(ctx context.Context, request LoginChallengeAuthorizeRequest) (LoginChallengeStatus, error) {
	id := strings.TrimSpace(request.ID)
	if strings.TrimSpace(request.Callback.State) == "" {
		return LoginChallengeStatus{}, ErrInvalid
	}
	stateHash := sha256.Sum256([]byte(request.Callback.State))
	var record loginChallengeRecord
	var err error
	if id == "" {
		record, err = s.repository.FindLoginChallengeByOAuthStateHash(ctx, stateHash[:])
		id = record.ID
	} else {
		record, err = s.repository.GetLoginChallenge(ctx, id)
	}
	if errors.Is(err, ErrNotFound) {
		return LoginChallengeStatus{}, ErrNotFound
	}
	if err != nil {
		return LoginChallengeStatus{}, err
	}
	if record.State != LoginChallengePending || !s.now().Before(record.ExpiresAt) {
		return LoginChallengeStatus{}, ErrAuthorizationExpired
	}
	if !bytes.Equal(record.OAuthStateHash, stateHash[:]) {
		return LoginChallengeStatus{}, ErrAuthorization
	}
	outcome, err := s.oauth.FinishLogin(ctx, request.Callback)
	if err != nil {
		return LoginChallengeStatus{}, err
	}
	if strings.TrimSpace(outcome.SessionToken) == "" {
		return LoginChallengeStatus{}, ErrAuthorization
	}
	ciphertext, err := s.cipher.Wrap(ctx, []byte(outcome.SessionToken), loginChallengeOutcomeAAD(id))
	if err != nil {
		return LoginChallengeStatus{}, err
	}
	now := s.now().UTC()
	record, err = s.repository.AuthorizeLoginChallenge(ctx, id, stateHash[:], loginChallengeOutcome{Token: tokenEnvelope{KeyVersion: s.cipher.Version(), Ciphertext: ciphertext}, ExpiresAt: outcome.ExpiresAt, UserID: outcome.UserID, ReturnTo: outcome.ReturnTo}, now)
	if err != nil {
		return LoginChallengeStatus{}, err
	}
	return loginChallengePublicStatus(record, now), nil
}

func (s *loginChallengeService) Status(ctx context.Context, request LoginChallengeBrowserRequest) (LoginChallengeStatus, error) {
	record, now, err := s.browserChallenge(ctx, request)
	if err != nil {
		return LoginChallengeStatus{}, err
	}
	return loginChallengePublicStatus(record, now), nil
}

func (s *loginChallengeService) Complete(ctx context.Context, request LoginChallengeBrowserRequest) (LoginOutcome, error) {
	id := strings.TrimSpace(request.ID)
	nonce := strings.TrimSpace(request.BrowserNonce)
	if id == "" || nonce == "" {
		return LoginOutcome{}, ErrInvalid
	}
	nonceHash := sha256.Sum256([]byte(nonce))
	record, err := s.repository.CompleteLoginChallenge(ctx, id, nonceHash[:], s.now().UTC())
	if err != nil {
		return LoginOutcome{}, err
	}
	if record.Outcome.Token.KeyVersion == "" || record.Outcome.Token.Ciphertext == "" {
		return LoginOutcome{}, ErrAuthorization
	}
	token, err := s.cipher.Unwrap(ctx, record.Outcome.Token.KeyVersion, record.Outcome.Token.Ciphertext, loginChallengeOutcomeAAD(id))
	if err != nil || len(token) == 0 {
		return LoginOutcome{}, ErrAuthorization
	}
	return LoginOutcome{SessionToken: string(token), ExpiresAt: record.Outcome.ExpiresAt, UserID: record.Outcome.UserID, ReturnTo: record.Outcome.ReturnTo}, nil
}

func (s *loginChallengeService) Cancel(ctx context.Context, request LoginChallengeBrowserRequest) (LoginChallengeStatus, error) {
	id := strings.TrimSpace(request.ID)
	nonce := strings.TrimSpace(request.BrowserNonce)
	if id == "" || nonce == "" {
		return LoginChallengeStatus{}, ErrInvalid
	}
	nonceHash := sha256.Sum256([]byte(nonce))
	now := s.now().UTC()
	record, err := s.repository.CancelLoginChallenge(ctx, id, nonceHash[:], now)
	if err != nil {
		return LoginChallengeStatus{}, err
	}
	return loginChallengePublicStatus(record, now), nil
}

func (s *loginChallengeService) browserChallenge(ctx context.Context, request LoginChallengeBrowserRequest) (loginChallengeRecord, time.Time, error) {
	id := strings.TrimSpace(request.ID)
	nonce := strings.TrimSpace(request.BrowserNonce)
	if id == "" || nonce == "" {
		return loginChallengeRecord{}, time.Time{}, ErrInvalid
	}
	record, err := s.repository.GetLoginChallenge(ctx, id)
	if err != nil {
		return loginChallengeRecord{}, time.Time{}, ErrAuthorization
	}
	nonceHash := sha256.Sum256([]byte(nonce))
	if !bytes.Equal(record.BrowserNonceHash, nonceHash[:]) {
		return loginChallengeRecord{}, time.Time{}, ErrAuthorization
	}
	return record, s.now().UTC(), nil
}

func oauthStateHash(rawURL string) ([]byte, error) {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return nil, ErrAuthorization
	}
	state := strings.TrimSpace(parsed.Query().Get("state"))
	if state == "" {
		return nil, ErrAuthorization
	}
	hash := sha256.Sum256([]byte(state))
	return hash[:], nil
}

func loginChallengePublicStatus(record loginChallengeRecord, now time.Time) LoginChallengeStatus {
	state := record.State
	if !now.Before(record.ExpiresAt) && state != LoginChallengeCompleted && state != LoginChallengeCanceled {
		state = LoginChallengeExpired
	}
	return LoginChallengeStatus{ID: record.ID, State: state, ExpiresAt: record.ExpiresAt}
}

func loginChallengeOutcomeAAD(id string) []byte {
	return []byte("enterpriseconnector:login-challenge:" + id)
}
