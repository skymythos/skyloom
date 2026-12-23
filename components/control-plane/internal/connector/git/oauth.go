package gitconnector

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/url"
	"strings"
	"time"
	"unicode"
)

// ErrOAuthAuthorization 表示 OAuth 授权无效、过期或被拒绝。
var ErrOAuthAuthorization = errors.New("git OAuth authorization failed")

// OAuthSettings 提供部署公开的 OAuth 回调地址。
type OAuthSettings struct {
	ResolveRedirectURI func(context.Context) (string, error)
	RedirectURI        string
}

// WithOAuthSettings 配置 OAuth 回调地址。
func WithOAuthSettings(v OAuthSettings) ServiceOption {
	return func(r *Registry) { r.oauthSettings = v }
}

// OAuthConfigStatus 是不含 client secret 的应用配置。
type OAuthConfigStatus struct {
	ConnectorID      string `json:"connectorId"`
	ClientID         string `json:"clientId"`
	SecretConfigured bool   `json:"secretConfigured"`
	Revision         uint64 `json:"revision"`
	RedirectURI      string `json:"redirectUri"`
}

// SaveOAuthConfigRequest 包含应用配置及乐观锁版本；nil secret 表示保留。
type SaveOAuthConfigRequest struct {
	ConnectorID      string  `json:"connectorId"`
	ClientID         string  `json:"clientId"`
	ClientSecret     *string `json:"clientSecret"`
	ExpectedRevision uint64  `json:"expectedRevision"`
}

// OAuthAuthorization 是一次授权的跳转地址及过期时间。
type OAuthAuthorization struct {
	AuthorizationURL string    `json:"authorizationUrl"`
	ExpiresAt        time.Time `json:"expiresAt"`
}

// OAuthOutcome 包含安全回跳路径与授权连接器。
type OAuthOutcome struct {
	ReturnTo           string
	ConnectorID        string
	UserID             string
	CredentialRevision uint64
}
type oauthTokens struct {
	AccessToken    string     `json:"access_token"`
	RefreshToken   string     `json:"refresh_token,omitempty"`
	TokenType      string     `json:"token_type"`
	Scope          string     `json:"scope"`
	ExpiresAt      *time.Time `json:"expires_at,omitempty"`
	ConfigRevision uint64     `json:"config_revision"`
	RedirectURI    string     `json:"redirect_uri"`
}

func (r *Registry) oauthRepo() (oauthRepository, error) {
	v, ok := r.repository.(oauthRepository)
	if !ok {
		return nil, ErrSecretUnavailable
	}
	return v, nil
}
func (r *Registry) redirectURI(ctx context.Context) (string, error) {
	v := r.oauthSettings.RedirectURI
	var err error
	if r.oauthSettings.ResolveRedirectURI != nil {
		v, err = r.oauthSettings.ResolveRedirectURI(ctx)
		if err != nil {
			return "", ErrSecretUnavailable
		}
	}
	u, e := url.Parse(v)
	if e != nil || u.Host == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Fragment != "" {
		return "", ErrSecretUnavailable
	}
	return v, nil
}
func oauthConfigAAD(id string) []byte  { return []byte("git-oauth-config\x00" + id) }
func oauthStateAAD(hash string) []byte { return []byte("git-oauth-state\x00" + hash) }

// OAuthConfigStatus 返回管理员可见的安全配置投影。
func (r *Registry) OAuthConfigStatus(ctx context.Context, id string) (OAuthConfigStatus, error) {
	if err := requireAdmin(ctx); err != nil {
		return OAuthConfigStatus{}, err
	}
	if !idPattern.MatchString(id) {
		return OAuthConfigStatus{}, ErrInvalid
	}
	connector, err := r.repository.GetConnector(ctx, id)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return OAuthConfigStatus{}, err
	}
	uri, _ := r.redirectURI(ctx)
	if errors.Is(err, ErrNotFound) {
		return OAuthConfigStatus{ConnectorID: id, RedirectURI: uri}, nil
	}
	repo, err := r.oauthRepo()
	if err != nil {
		return OAuthConfigStatus{}, err
	}
	v, err := repo.GetOAuthConfig(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return OAuthConfigStatus{ConnectorID: id, RedirectURI: uri}, nil
	}
	if err != nil {
		return OAuthConfigStatus{}, err
	}
	return OAuthConfigStatus{ConnectorID: id, ClientID: v.ClientID, SecretConfigured: bindingMatches(connector, v.Ciphertext), Revision: v.Revision, RedirectURI: uri}, nil
}

// SaveOAuthConfig 保存绑定连接器定义的加密应用配置。
func (r *Registry) SaveOAuthConfig(ctx context.Context, req SaveOAuthConfigRequest) (OAuthConfigStatus, error) {
	if err := requireAdmin(ctx); err != nil {
		return OAuthConfigStatus{}, err
	}
	if !validOAuthConfigRequest(req) {
		return OAuthConfigStatus{}, ErrInvalid
	}
	connector, err := r.repository.GetConnector(ctx, req.ConnectorID)
	if err != nil {
		return OAuthConfigStatus{}, err
	}
	repo, err := r.oauthRepo()
	if err != nil {
		return OAuthConfigStatus{}, err
	}
	secret, err := r.oauthConfigSecret(ctx, repo, connector, req)
	if err != nil {
		return OAuthConfigStatus{}, err
	}
	cipher, wrapped, err := r.encryptBound(ctx, connector, secret, oauthConfigAAD(connector.ID))
	if err != nil {
		return OAuthConfigStatus{}, ErrSecretUnavailable
	}
	saved, err := repo.SaveOAuthConfig(ctx, oauthConfigRecord{ConnectorID: connector.ID, ClientID: req.ClientID, Ciphertext: cipher, WrappedDEK: wrapped, KeyVersion: r.keys.Version(), UpdatedAt: r.now().UTC()}, req.ExpectedRevision)
	if err != nil {
		return OAuthConfigStatus{}, err
	}
	uri, _ := r.redirectURI(ctx)
	return OAuthConfigStatus{ConnectorID: connector.ID, ClientID: saved.ClientID, SecretConfigured: true, Revision: saved.Revision, RedirectURI: uri}, nil
}
func validOAuthConfigRequest(req SaveOAuthConfigRequest) bool {
	return idPattern.MatchString(req.ConnectorID) && req.ClientID != "" && strings.TrimSpace(req.ClientID) == req.ClientID && len(req.ClientID) <= 1024
}
func (r *Registry) oauthConfigSecret(ctx context.Context, repo oauthRepository, connector Connector, req SaveOAuthConfigRequest) (string, error) {
	old, err := repo.GetOAuthConfig(ctx, req.ConnectorID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return "", err
	}
	secret := ""
	if req.ClientSecret != nil {
		secret = *req.ClientSecret
	} else if err == nil && old.ClientID == req.ClientID {
		secret, err = r.decryptBound(ctx, connector, old.Ciphertext, old.WrappedDEK, old.KeyVersion, oauthConfigAAD(connector.ID))
		if err != nil {
			return "", err
		}
	}
	if secret == "" || len(secret) > 16384 || strings.TrimSpace(secret) != secret {
		return "", ErrInvalid
	}
	return secret, nil
}
func randomOAuth() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
func stateHash(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
func validReturnTo(s string) bool {
	if len(s) == 0 || len(s) > 2048 || !strings.HasPrefix(s, "/") {
		return false
	}
	u, err := url.Parse(s)
	if err != nil || !validReturnPath(u) {
		return false
	}
	// Query encoding is needed for selector values. Decoding it once must not
	// reveal controls or malformed escapes; it cannot change the destination.
	if _, err = url.QueryUnescape(u.RawQuery); err != nil {
		return false
	}
	decoded, err := url.QueryUnescape(s)
	if err != nil {
		return false
	}
	return safeReturnCharacters(decoded)
}
func safeReturnCharacters(decoded string) bool {
	for _, c := range decoded {
		if unicode.IsControl(c) || c == '\\' {
			return false
		}
	}
	return true
}
func validReturnPath(u *url.URL) bool {
	return u.Host == "" && u.Scheme == "" && u.User == nil && strings.HasPrefix(u.Path, "/") && !strings.HasPrefix(u.Path, "//") && !strings.ContainsAny(u.Path, "\\%")
}
func oauthPaths(p Provider) (string, string, string) {
	if p == ProviderGitHub {
		return "/login/oauth/authorize", "/login/oauth/access_token", "repo read:user offline_access"
	}
	return "/oauth/authorize", "/oauth/token", "api write_repository read_user"
}

// BeginAuthorization 创建一次绑定当前用户的一次性 PKCE 授权。
func (r *Registry) BeginAuthorization(ctx context.Context, id, returnTo string) (OAuthAuthorization, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return OAuthAuthorization{}, err
	}
	if !validReturnTo(returnTo) {
		return OAuthAuthorization{}, ErrInvalid
	}
	repo, err := r.oauthRepo()
	if err != nil {
		return OAuthAuthorization{}, err
	}
	connector, config, err := r.oauthAuthorizationConfig(ctx, repo, id)
	if err != nil {
		return OAuthAuthorization{}, err
	}
	uri, err := r.redirectURI(ctx)
	if err != nil {
		return OAuthAuthorization{}, err
	}
	state, verifier, cipher, wrapped, err := r.newOAuthState(ctx, connector)
	if err != nil {
		return OAuthAuthorization{}, err
	}
	hash := stateHash(state)
	revision, err := r.oauthCredentialBaseline(ctx, user, id)
	if err != nil {
		return OAuthAuthorization{}, err
	}
	expires := r.now().UTC().Add(10 * time.Minute)
	tx := oauthTransactionRecord{StateHash: hash, ConnectorID: id, UserID: user, Ciphertext: cipher, WrappedDEK: wrapped, KeyVersion: r.keys.Version(), ReturnTo: returnTo, RedirectURI: uri, ConnectorRevision: connector.Revision, ConfigRevision: config.Revision, CredentialRevision: revision, ExpiresAt: expires}
	if err = repo.SaveOAuthTransaction(ctx, tx); err != nil {
		return OAuthAuthorization{}, err
	}
	path, _, scope := oauthPaths(connector.Provider)
	challenge := sha256.Sum256([]byte(verifier))
	q := url.Values{"client_id": {config.ClientID}, "redirect_uri": {uri}, "response_type": {"code"}, "scope": {scope}, "state": {state}, "code_challenge": {base64.RawURLEncoding.EncodeToString(challenge[:])}, "code_challenge_method": {"S256"}}
	return OAuthAuthorization{AuthorizationURL: strings.TrimRight(connector.BaseURL, "/") + path + "?" + q.Encode(), ExpiresAt: expires}, nil
}

func (r *Registry) oauthAuthorizationConfig(ctx context.Context, repo oauthRepository, id string) (Connector, oauthConfigRecord, error) {
	connector, err := r.repository.GetConnector(ctx, id)
	if err != nil || !connector.Enabled {
		return Connector{}, oauthConfigRecord{}, ErrNotFound
	}
	config, err := repo.GetOAuthConfig(ctx, id)
	if err != nil || !bindingMatches(connector, config.Ciphertext) {
		return Connector{}, oauthConfigRecord{}, ErrSecretUnavailable
	}
	return connector, config, nil
}

func (r *Registry) newOAuthState(ctx context.Context, connector Connector) (string, string, string, string, error) {
	state, err := randomOAuth()
	if err != nil {
		return "", "", "", "", ErrSecretUnavailable
	}
	verifier, err := randomOAuth()
	if err != nil {
		return "", "", "", "", ErrSecretUnavailable
	}
	cipher, wrapped, err := r.encryptBound(ctx, connector, verifier, oauthStateAAD(stateHash(state)))
	if err != nil {
		return "", "", "", "", ErrSecretUnavailable
	}
	return state, verifier, cipher, wrapped, nil
}

func (r *Registry) oauthCredentialBaseline(ctx context.Context, user, id string) (uint64, error) {
	credential, err := r.repository.GetCredential(ctx, user, id, 0)
	if err == nil {
		return credential.Revision, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return 0, err
	}
	all, err := r.repository.ListCredentials(ctx, user)
	if err != nil {
		return 0, err
	}
	for _, v := range all {
		if v.ConnectorID == id {
			return v.Revision, nil
		}
	}
	return 0, nil
}

// FinishAuthorizationCallback 仅允许发起授权的登录用户消费 state 并保存授权。
// issuer 为 nil 时兼容未发送 iss 的供应商；有值时必须精确匹配事务绑定的授权服务器。
// 例如 GitHub 的 /login/oauth 标识匹配后才交换 code；错值或空值返回 ErrOAuthAuthorization，
// 保留站内回跳信息但不请求令牌、不写入凭据，已消费的 state 不可重放。
func (r *Registry) FinishAuthorizationCallback(ctx context.Context, state, code string, issuer *string) (OAuthOutcome, error) {
	user, err := currentUser(ctx)
	if err != nil {
		return OAuthOutcome{}, ErrOAuthAuthorization
	}
	repo, err := r.oauthRepo()
	if err != nil {
		return OAuthOutcome{}, err
	}
	if len(state) != 43 {
		return OAuthOutcome{}, ErrOAuthAuthorization
	}
	tx, err := repo.TakeOAuthTransaction(ctx, stateHash(state), user)
	if err != nil {
		return OAuthOutcome{}, ErrOAuthAuthorization
	}
	out := OAuthOutcome{ReturnTo: tx.ReturnTo, ConnectorID: tx.ConnectorID}
	if !r.oauthCallbackValid(tx, code) {
		return out, ErrOAuthAuthorization
	}
	connector, config, secret, verifier, err := r.oauthCallbackInputs(ctx, repo, tx)
	if err != nil {
		return out, err
	}
	if !oauthIssuerValid(connector, issuer) {
		return out, ErrOAuthAuthorization
	}
	tokens, err := r.exchangeOAuth(ctx, connector, config, secret, url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {tx.RedirectURI}, "code_verifier": {verifier}})
	if err != nil {
		return out, err
	}
	tokens.ConfigRevision, tokens.RedirectURI = config.Revision, tx.RedirectURI
	revision, err := r.saveOAuthGrant(ctx, repo, connector, tx, tokens)
	if err != nil {
		return out, err
	}
	out.UserID = tx.UserID
	out.CredentialRevision = revision
	return out, nil
}

func oauthIssuerValid(connector Connector, issuer *string) bool {
	if issuer == nil {
		return true
	}
	expected := strings.TrimRight(connector.BaseURL, "/")
	// 公共站点的元数据不带默认端口，现有连接器配置允许显式 :443。
	switch expected {
	case "https://github.com:443":
		expected = "https://github.com"
	case "https://gitlab.com:443":
		expected = "https://gitlab.com"
	}
	if connector.Provider == ProviderGitHub {
		expected += "/login/oauth"
	}
	return *issuer == expected
}

func (r *Registry) oauthCallbackValid(tx oauthTransactionRecord, code string) bool {
	return r.now().Before(tx.ExpiresAt) && code != "" && len(code) <= 16384
}

func (r *Registry) saveOAuthGrant(ctx context.Context, repo oauthRepository, connector Connector, tx oauthTransactionRecord, tokens oauthTokens) (uint64, error) {
	data, err := encodeOAuthTokens(tokens)
	if err != nil {
		return 0, ErrOAuthAuthorization
	}
	revision := tx.CredentialRevision + 1
	cipher, wrapped, err := r.encryptBound(ctx, connector, string(data), credentialAAD(tx.UserID, connector.ID, revision))
	if err != nil {
		return 0, ErrSecretUnavailable
	}
	_, err = repo.CompleteOAuthCredential(ctx, tx, encryptedCredential{UserID: tx.UserID, ConnectorID: connector.ID, Ciphertext: cipher, WrappedDEK: wrapped, KeyVersion: r.keys.Version(), Configured: true, Revision: revision, AuthorizationType: "oauth", ExpiresAt: tokens.ExpiresAt, UpdatedAt: r.now().UTC()})
	if err != nil {
		return 0, ErrOAuthAuthorization
	}
	return revision, nil
}

func (r *Registry) oauthCallbackInputs(ctx context.Context, repo oauthRepository, tx oauthTransactionRecord) (Connector, oauthConfigRecord, string, string, error) {
	connector, err := r.repository.GetConnector(ctx, tx.ConnectorID)
	if err != nil || !connector.Enabled || connector.Revision != tx.ConnectorRevision {
		return Connector{}, oauthConfigRecord{}, "", "", ErrOAuthAuthorization
	}
	config, err := repo.GetOAuthConfig(ctx, connector.ID)
	if err != nil || config.Revision != tx.ConfigRevision {
		return Connector{}, oauthConfigRecord{}, "", "", ErrOAuthAuthorization
	}
	secret, err := r.decryptBound(ctx, connector, config.Ciphertext, config.WrappedDEK, config.KeyVersion, oauthConfigAAD(connector.ID))
	if err != nil {
		return Connector{}, oauthConfigRecord{}, "", "", ErrOAuthAuthorization
	}
	verifier, err := r.decryptBound(ctx, connector, tx.Ciphertext, tx.WrappedDEK, tx.KeyVersion, oauthStateAAD(tx.StateHash))
	if err != nil {
		return Connector{}, oauthConfigRecord{}, "", "", ErrOAuthAuthorization
	}
	return connector, config, secret, verifier, nil
}
