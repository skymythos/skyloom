package customconnector

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

const tokenResponseLimit = 1 << 20

type HTTPExchanger struct{ client *http.Client }

func NewHTTPExchanger(client *http.Client) *HTTPExchanger {
	return &HTTPExchanger{client: safehttp.CloneWithTimeout(client, 15*time.Second, true)}
}

func (e *HTTPExchanger) Exchange(ctx context.Context, connector Connector, clientSecret, code, verifier, redirectURI string) (TokenGrant, error) {
	return e.exchange(ctx, connector, clientSecret, url.Values{"grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {verifier}, "redirect_uri": {redirectURI}})
}
func (e *HTTPExchanger) Refresh(ctx context.Context, connector Connector, clientSecret, refreshToken, _ string) (TokenGrant, error) {
	return e.exchange(ctx, connector, clientSecret, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refreshToken}})
}

func (e *HTTPExchanger) exchange(ctx context.Context, connector Connector, clientSecret string, form url.Values) (TokenGrant, error) {
	if !safeOAuthURL(connector.TokenURL, false) || strings.TrimSpace(connector.ClientID) == "" || clientSecret == "" || strings.ContainsAny(clientSecret, "\x00\r\n") {
		return TokenGrant{}, ErrInvalid
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, connector.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return TokenGrant{}, ErrProvider
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Accept", "application/json")
	request.SetBasicAuth(connector.ClientID, clientSecret)
	response, err := e.client.Do(request)
	if err != nil {
		return TokenGrant{}, ErrProvider
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, tokenResponseLimit))
		return TokenGrant{}, ErrProvider
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, tokenResponseLimit+1))
	if err != nil || len(body) > tokenResponseLimit {
		return TokenGrant{}, ErrProvider
	}
	var payload struct {
		AccessToken  string      `json:"access_token"`
		RefreshToken string      `json:"refresh_token"`
		TokenType    string      `json:"token_type"`
		Scope        string      `json:"scope"`
		ExpiresIn    json.Number `json:"expires_in"`
	}
	decoder := json.NewDecoder(strings.NewReader(string(body)))
	decoder.UseNumber()
	if decoder.Decode(&payload) != nil || strings.TrimSpace(payload.AccessToken) == "" || len(payload.AccessToken) > 64<<10 || strings.ContainsRune(payload.AccessToken, '\x00') || len(payload.RefreshToken) > 64<<10 || strings.ContainsRune(payload.RefreshToken, '\x00') {
		return TokenGrant{}, ErrProvider
	}
	grant := TokenGrant{AccessToken: strings.TrimSpace(payload.AccessToken), RefreshToken: strings.TrimSpace(payload.RefreshToken), TokenType: strings.TrimSpace(payload.TokenType), Scopes: normalizeScopes(strings.Fields(payload.Scope))}
	if payload.ExpiresIn != "" {
		seconds, parseErr := strconv.ParseInt(string(payload.ExpiresIn), 10, 64)
		if parseErr != nil || seconds <= 0 || seconds > int64((365*24*time.Hour)/time.Second) {
			return TokenGrant{}, ErrProvider
		}
		expires := time.Now().UTC().Add(time.Duration(seconds) * time.Second)
		grant.ExpiresAt = &expires
	}
	return grant, nil
}

var _ OAuthExchanger = (*HTTPExchanger)(nil)
