package gitconnector

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type oauthResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	Scope        string `json:"scope"`
	ExpiresIn    *int64 `json:"expires_in"`
}

func oauthScopeValid(provider Provider, scope string) bool {
	if scope == "" {
		return true
	}
	parts := strings.FieldsFunc(scope, func(r rune) bool { return r == ' ' || r == ',' })
	has := map[string]bool{}
	for _, part := range parts {
		has[part] = true
	}
	if provider == ProviderGitHub {
		return has["repo"] && (has["read:user"] || has["user"])
	}
	return has["api"] && has["write_repository"] && has["read_user"]
}
func (r *Registry) exchangeOAuth(ctx context.Context, connector Connector, config oauthConfigRecord, secret string, form url.Values) (oauthTokens, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	_, path, _ := oauthPaths(connector.Provider)
	form.Set("client_id", config.ClientID)
	form.Set("client_secret", secret)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(connector.BaseURL, "/")+path, strings.NewReader(form.Encode()))
	if err != nil {
		return oauthTokens{}, ErrOAuthAuthorization
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	client, ok := noRedirectHTTPClient(r.httpClient)
	if !ok {
		return oauthTokens{}, ErrOAuthAuthorization
	}
	response, err := client.Do(req)
	if err != nil {
		return oauthTokens{}, ErrOAuthAuthorization
	}
	// Closing a consumed response cannot affect the already-read exchange result.
	defer func() { _ = response.Body.Close() }()
	return r.decodeOAuthResponse(connector.Provider, response)
}
func (r *Registry) decodeOAuthResponse(provider Provider, response *http.Response) (oauthTokens, error) {
	if response.StatusCode != http.StatusOK {
		return oauthTokens{}, ErrOAuthAuthorization
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, 65537))
	if err != nil || len(data) > 65536 {
		return oauthTokens{}, ErrOAuthAuthorization
	}
	var payload oauthResponse
	if json.Unmarshal(data, &payload) != nil || !validOAuthResponse(provider, payload) {
		return oauthTokens{}, ErrOAuthAuthorization
	}
	v := oauthTokens{AccessToken: payload.AccessToken, RefreshToken: payload.RefreshToken, TokenType: payload.TokenType, Scope: payload.Scope}
	if payload.ExpiresIn != nil {
		expiry := r.now().UTC().Add(time.Duration(*payload.ExpiresIn) * time.Second)
		v.ExpiresAt = &expiry
	}
	return v, nil
}
func validOAuthResponse(provider Provider, v oauthResponse) bool {
	if v.AccessToken == "" || len(v.AccessToken) > 16384 || strings.ContainsAny(v.AccessToken, "\x00\r\n") {
		return false
	}
	if !strings.EqualFold(v.TokenType, "bearer") || !oauthScopeValid(provider, v.Scope) {
		return false
	}
	return v.ExpiresIn == nil || (*v.ExpiresIn > 0 && *v.ExpiresIn <= 315360000)
}

// encodeOAuthTokens produces a secret-bearing intermediate used only for encryption.
func encodeOAuthTokens(v oauthTokens) ([]byte, error) {
	return json.Marshal(map[string]any{"access_token": v.AccessToken, "refresh_token": v.RefreshToken, "token_type": v.TokenType, "scope": v.Scope, "expires_at": v.ExpiresAt, "config_revision": v.ConfigRevision, "redirect_uri": v.RedirectURI})
}
func (r *Registry) personalCredentialSecret(ctx context.Context, connector Connector, credential encryptedCredential) (string, error) {
	if credential.AuthorizationType != "oauth" {
		return r.decryptBound(ctx, connector, credential.Ciphertext, credential.WrappedDEK, credential.KeyVersion, credentialAAD(credential.UserID, connector.ID, credential.Revision))
	}
	repo, err := r.oauthRepo()
	if err != nil {
		return "", ErrSecretUnavailable
	}
	config, err := repo.GetOAuthConfig(ctx, connector.ID)
	if err != nil {
		return "", ErrSecretUnavailable
	}
	appSecret, err := r.decryptBound(ctx, connector, config.Ciphertext, config.WrappedDEK, config.KeyVersion, oauthConfigAAD(connector.ID))
	if err != nil {
		return "", ErrSecretUnavailable
	}
	var access string
	_, err = repo.MutateOAuthCredential(ctx, connector, config.Revision, credential, func(current encryptedCredential) (encryptedCredential, error) {
		var e error
		current, access, e = r.resolveOAuthToken(ctx, connector, config, appSecret, current)
		return current, e
	})
	if err != nil {
		return "", ErrSecretUnavailable
	}
	return access, nil
}
func (r *Registry) resolveOAuthToken(ctx context.Context, connector Connector, config oauthConfigRecord, appSecret string, current encryptedCredential) (encryptedCredential, string, error) {
	plaintext, err := r.decryptBound(ctx, connector, current.Ciphertext, current.WrappedDEK, current.KeyVersion, credentialAAD(current.UserID, connector.ID, current.Revision))
	if err != nil {
		return current, "", ErrSecretUnavailable
	}
	var tokens oauthTokens
	if json.Unmarshal([]byte(plaintext), &tokens) != nil || tokens.AccessToken == "" || tokens.ConfigRevision != config.Revision {
		return current, "", ErrSecretUnavailable
	}
	if tokens.ExpiresAt == nil || r.now().Add(time.Minute).Before(*tokens.ExpiresAt) {
		r.clearOAuthRefreshFailed(current.UserID, connector.ID)
		return current, tokens.AccessToken, nil
	}
	refreshed, err := r.refreshOAuthTokens(ctx, connector, config, appSecret, tokens)
	if err != nil {
		r.markOAuthRefreshFailed(current.UserID, connector.ID, current.Revision)
		return current, "", err
	}
	encoded, err := encodeOAuthTokens(refreshed)
	if err != nil {
		return current, "", ErrSecretUnavailable
	}
	cipher, wrapped, err := r.encryptBound(ctx, connector, string(encoded), credentialAAD(current.UserID, connector.ID, current.Revision))
	if err != nil {
		return current, "", ErrSecretUnavailable
	}
	current.Ciphertext, current.WrappedDEK, current.KeyVersion = cipher, wrapped, r.keys.Version()
	current.ExpiresAt, current.UpdatedAt = refreshed.ExpiresAt, r.now().UTC()
	r.clearOAuthRefreshFailed(current.UserID, connector.ID)
	return current, refreshed.AccessToken, nil
}
func (r *Registry) refreshOAuthTokens(ctx context.Context, connector Connector, config oauthConfigRecord, appSecret string, tokens oauthTokens) (oauthTokens, error) {
	if tokens.RefreshToken == "" {
		return oauthTokens{}, ErrSecretUnavailable
	}
	form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tokens.RefreshToken}}
	if connector.Provider == ProviderGitLab {
		if tokens.RedirectURI == "" {
			return oauthTokens{}, ErrSecretUnavailable
		}
		form.Set("redirect_uri", tokens.RedirectURI)
	}
	refreshed, err := r.exchangeOAuth(ctx, connector, config, appSecret, form)
	if err != nil {
		return oauthTokens{}, ErrSecretUnavailable
	}
	if refreshed.RefreshToken == "" {
		refreshed.RefreshToken = tokens.RefreshToken
	}
	if refreshed.Scope == "" {
		refreshed.Scope = tokens.Scope
	}
	refreshed.ConfigRevision, refreshed.RedirectURI = config.Revision, tokens.RedirectURI
	return refreshed, nil
}

func (r *Registry) oauthCredentialConfigCurrent(ctx context.Context, connector Connector, credential encryptedCredential) bool {
	repo, err := r.oauthRepo()
	if err != nil {
		return false
	}
	config, err := repo.GetOAuthConfig(ctx, connector.ID)
	if err != nil || !bindingMatches(connector, config.Ciphertext) {
		return false
	}
	raw, err := r.decryptBound(ctx, connector, credential.Ciphertext, credential.WrappedDEK, credential.KeyVersion, credentialAAD(credential.UserID, connector.ID, credential.Revision))
	if err != nil {
		return false
	}
	var tokens oauthTokens
	if json.Unmarshal([]byte(raw), &tokens) != nil || tokens.ConfigRevision != config.Revision {
		return false
	}
	if r.hasOAuthRefreshFailed(credential.UserID, connector.ID, credential.Revision) {
		return false
	}
	// Expired OAuth tokens without a refresh token cannot be refreshed silently in background resolution.
	if tokens.ExpiresAt != nil && !r.now().Add(time.Minute).Before(*tokens.ExpiresAt) && strings.TrimSpace(tokens.RefreshToken) == "" {
		return false
	}
	return true
}

func oauthFailureKey(userID, connectorID string) string {
	return userID + "\x00" + connectorID
}

func (r *Registry) markOAuthRefreshFailed(userID, connectorID string, revision uint64) {
	r.oauthRefreshFailed.Store(oauthFailureKey(userID, connectorID), revision)
}

func (r *Registry) clearOAuthRefreshFailed(userID, connectorID string) {
	r.oauthRefreshFailed.Delete(oauthFailureKey(userID, connectorID))
}

func (r *Registry) hasOAuthRefreshFailed(userID, connectorID string, revision uint64) bool {
	rev, ok := r.oauthRefreshFailed.Load(oauthFailureKey(userID, connectorID))
	return ok && rev == revision
}
