package oauth

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/mcp-gateway/internal/storage"
)

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int64  `json:"expires_in"`
	Error        string `json:"error"`
}

func (response tokenResponse) grant(client clientConfig, previousRefresh string, now time.Time) grant {
	refresh := response.RefreshToken
	if refresh == "" {
		refresh = previousRefresh
	}
	result := grant{Status: "authorized", Client: client, AccessToken: response.AccessToken, RefreshToken: refresh}
	if response.ExpiresIn > 0 {
		result.ExpiresAt = now.Add(time.Duration(response.ExpiresIn) * time.Second)
	}
	return result
}

// Token 仅向 Gateway 内部转发层返回 access token；过期时以持久化 CAS 租约串行刷新。
// 刷新和撤权交错时返回 ErrRevoked，绝不返回刷新得到的旧授权令牌。
func (m *Manager) Token(ctx context.Context, id string) (string, error) {
	for range 400 {
		token, retry, err := m.tryToken(ctx, id)
		if !retry {
			return token, err
		}
	}
	return "", errors.New("oauth refresh contention")
}

func (m *Manager) tryToken(ctx context.Context, id string) (string, bool, error) {
	current, version, err := m.readGrant(ctx, id)
	if errors.Is(err, storage.ErrNotFound) {
		return "", false, ErrAuthorizationRequired
	}
	if err != nil {
		return "", false, err
	}
	if err = usableGrant(current); err != nil {
		return "", false, err
	}
	if !expired(current, m.now()) {
		return current.AccessToken, false, nil
	}
	if current.RefreshToken == "" {
		return "", false, ErrAuthorizationRequired
	}
	if m.now().Before(current.RefreshingUntil) {
		err = pauseRefresh(ctx)
		return "", err == nil, err
	}
	leased := current
	leased.RefreshingUntil = m.now().Add(30 * time.Second)
	err = m.write(ctx, tokenKey(id), leased, version)
	if errors.Is(err, storage.ErrConflict) {
		return "", true, nil
	}
	if err != nil {
		return "", false, err
	}
	token, err := m.refresh(ctx, id, leased, version+1)
	return token, false, err
}

func usableGrant(current grant) error {
	if current.Status == "revoked" {
		return ErrRevoked
	}
	if current.Status != "authorized" {
		return ErrAuthorizationRequired
	}
	return nil
}

func pauseRefresh(ctx context.Context) error {
	timer := time.NewTimer(50 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (m *Manager) refresh(ctx context.Context, id string, current grant, version uint64) (string, error) {
	values := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {current.RefreshToken}}
	response, err := m.exchange(ctx, current.Client, values)
	if err != nil {
		return "", m.finishRefreshFailure(ctx, id, current, version, err)
	}
	next := response.grant(current.Client, current.RefreshToken, m.now())
	if err = m.write(ctx, tokenKey(id), next, version); err != nil {
		if errors.Is(err, storage.ErrConflict) {
			return "", ErrRevoked
		}
		return "", err
	}
	return next.AccessToken, nil
}

func (m *Manager) finishRefreshFailure(ctx context.Context, id string, current grant, version uint64, failure error) error {
	current.RefreshingUntil = time.Time{}
	if errors.Is(failure, ErrAuthorizationRequired) {
		current.Status, current.AccessToken, current.RefreshToken = "authorization_required", "", ""
	}
	if err := m.write(ctx, tokenKey(id), current, version); err != nil {
		if errors.Is(err, storage.ErrConflict) {
			return ErrRevoked
		}
		return err
	}
	return failure
}

func (m *Manager) exchange(ctx context.Context, client clientConfig, values url.Values) (tokenResponse, error) {
	if err := m.validateURL(client.TokenURL); err != nil {
		return tokenResponse{}, err
	}
	values.Set("client_id", client.ClientID)
	if client.Resource != "" {
		values.Set("resource", client.Resource)
	}
	if client.AuthMethod == "client_secret_post" {
		values.Set("client_secret", client.ClientSecret)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, client.TokenURL, strings.NewReader(values.Encode()))
	if err != nil {
		return tokenResponse{}, errors.New("oauth invalid token request")
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Accept", "application/json")
	if client.AuthMethod == "client_secret_basic" {
		request.SetBasicAuth(url.QueryEscape(client.ClientID), url.QueryEscape(client.ClientSecret))
	}
	response, err := m.client.Do(request)
	if err != nil {
		return tokenResponse{}, errors.New("oauth authorization server unavailable")
	}
	defer func() { _ = response.Body.Close() }()
	return readToken(response)
}

func readToken(response *http.Response) (tokenResponse, error) {
	body, err := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
	if err != nil || len(body) > 1<<20 {
		return tokenResponse{}, errors.New("oauth token response read failed")
	}
	var token tokenResponse
	if json.Unmarshal(body, &token) != nil {
		return token, errors.New("oauth invalid token response")
	}
	if token.Error == "invalid_grant" {
		return tokenResponse{}, ErrAuthorizationRequired
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 || token.Error != "" {
		return tokenResponse{}, errors.New("oauth token exchange rejected")
	}
	if !validToken(token) {
		return tokenResponse{}, errors.New("oauth invalid token response")
	}
	return token, nil
}

func validToken(token tokenResponse) bool {
	return token.AccessToken != "" && strings.EqualFold(token.TokenType, "Bearer") && token.ExpiresIn >= 0 && token.ExpiresIn <= 315360000
}
