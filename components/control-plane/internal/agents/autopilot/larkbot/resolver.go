package larkbot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safeio"
)

const (
	feishuOpenOrigin   = "https://open.feishu.cn"
	larkOpenOrigin     = "https://open.larksuite.com"
	defaultTimeout     = 15 * time.Second
	maxResponseBytes   = 256 << 10
	tokenRefreshMargin = 5 * time.Minute
	scopesCacheTTL     = 5 * time.Minute
	scopeDeniedCode    = 99991672
)

var (
	ErrUnavailable         = errors.New("lark bot runtime unavailable")
	ErrBindingRequired     = errors.New("lark bot im binding required")
	ErrCredentialInvalid   = errors.New("lark bot credentials rejected")
	ErrProviderUnreachable = errors.New("lark provider unavailable")
)

type Connection struct {
	ID            string
	WorkspaceID   string
	AgentID       string
	Provider      string
	AppID         string
	ExternalScope string
	Revision      uint64
}

type Grant struct {
	ConnectionID       string
	Provider           string
	AppID              string
	ExternalScope      string
	TenantAccessToken  string
	AppTenantScopes    []string
	ScopesIntrospected bool
}

type cachedToken struct {
	token     string
	expiresAt time.Time
}

type cachedScopes struct {
	scopes       []string
	introspected bool
	expiresAt    time.Time
}

type Resolver struct {
	LoadConnection func(ctx context.Context, workspaceID, agentID, connectionID string) (Connection, map[string]string, error)
	Transport      http.RoundTripper
	Now            func() time.Time

	mu     sync.Mutex
	tokens map[string]cachedToken
	scopes map[string]cachedScopes
}

func NewResolver(load func(ctx context.Context, workspaceID, agentID, connectionID string) (Connection, map[string]string, error)) *Resolver {
	return &Resolver{
		LoadConnection: load,
		tokens:         make(map[string]cachedToken),
		scopes:         make(map[string]cachedScopes),
	}
}

func (r *Resolver) now() time.Time {
	if r != nil && r.Now != nil {
		return r.Now().UTC()
	}
	return time.Now().UTC()
}

func (r *Resolver) httpClient() *http.Client {
	if r != nil && r.Transport != nil {
		return safehttp.NewWithTransport(r.Transport, defaultTimeout, true)
	}
	return safehttp.New(defaultTimeout)
}

func (r *Resolver) ResolveAgentLarkBotGrant(ctx context.Context, workspaceID, agentID, connectionID string, issueToken bool) (Grant, error) {
	if r == nil || r.LoadConnection == nil {
		return Grant{}, ErrUnavailable
	}
	conn, creds, err := r.LoadConnection(ctx, workspaceID, agentID, connectionID)
	if err != nil {
		return Grant{}, err
	}
	origin := providerOrigin(conn.Provider)
	if origin == "" {
		return Grant{}, ErrBindingRequired
	}
	grant := Grant{
		ConnectionID:  conn.ID,
		Provider:      strings.ToLower(strings.TrimSpace(conn.Provider)),
		AppID:         conn.AppID,
		ExternalScope: conn.ExternalScope,
	}
	token, err := r.cachedTenantAccessToken(ctx, conn, origin, creds)
	if err != nil {
		return Grant{}, err
	}
	if issueToken {
		grant.TenantAccessToken = token
	}
	scopes, introspected := r.cachedAppTenantScopes(ctx, conn, origin, token)
	grant.AppTenantScopes = scopes
	grant.ScopesIntrospected = introspected
	return grant, nil
}

func providerOrigin(provider string) string {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "feishu":
		return feishuOpenOrigin
	case "lark":
		return larkOpenOrigin
	default:
		return ""
	}
}

func cacheKey(conn Connection) string {
	return conn.ID + ":" + strconv.FormatUint(conn.Revision, 10) + ":" + conn.AppID
}

func (r *Resolver) cachedTenantAccessToken(ctx context.Context, conn Connection, origin string, creds map[string]string) (string, error) {
	key := cacheKey(conn)
	now := r.now()
	r.mu.Lock()
	if hit, ok := r.tokens[key]; ok && now.Before(hit.expiresAt) {
		r.mu.Unlock()
		return hit.token, nil
	}
	r.mu.Unlock()

	token, ttl, err := fetchTenantToken(ctx, r.httpClient(), origin, creds["appId"], creds["appSecret"])
	if err != nil {
		return "", err
	}
	ttl = max(ttl-tokenRefreshMargin, time.Minute)
	r.mu.Lock()
	if r.tokens == nil {
		r.tokens = make(map[string]cachedToken)
	}
	r.tokens[key] = cachedToken{token: token, expiresAt: now.Add(ttl)}
	r.mu.Unlock()
	return token, nil
}

func (r *Resolver) cachedAppTenantScopes(ctx context.Context, conn Connection, origin, token string) ([]string, bool) {
	key := cacheKey(conn)
	now := r.now()
	r.mu.Lock()
	if hit, ok := r.scopes[key]; ok && now.Before(hit.expiresAt) {
		scopes := slices.Clone(hit.scopes)
		r.mu.Unlock()
		return scopes, hit.introspected
	}
	r.mu.Unlock()

	scopes, introspected, err := fetchTenantScopes(ctx, r.httpClient(), origin, conn.AppID, token)
	if err != nil {
		return nil, false
	}
	r.mu.Lock()
	if r.scopes == nil {
		r.scopes = make(map[string]cachedScopes)
	}
	r.scopes[key] = cachedScopes{
		scopes:       slices.Clone(scopes),
		introspected: introspected,
		expiresAt:    now.Add(scopesCacheTTL),
	}
	r.mu.Unlock()
	return scopes, introspected
}

func fetchTenantToken(ctx context.Context, client *http.Client, origin, appID, secret string) (string, time.Duration, error) {
	body, err := json.Marshal(map[string]string{"app_id": strings.TrimSpace(appID), "app_secret": strings.TrimSpace(secret)})
	if err != nil {
		return "", 0, ErrProviderUnreachable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, origin+"/open-apis/auth/v3/tenant_access_token/internal", bytes.NewReader(body))
	if err != nil {
		return "", 0, ErrProviderUnreachable
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	resp, err := client.Do(req)
	if err != nil {
		return "", 0, ErrProviderUnreachable
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := safeio.ReadAllLimit(resp.Body, maxResponseBytes)
	if err != nil || resp.StatusCode != http.StatusOK {
		return "", 0, ErrProviderUnreachable
	}
	return parseTenantTokenResponse(raw)
}

func parseTenantTokenResponse(raw []byte) (string, time.Duration, error) {
	var parsed struct {
		Code   *int   `json:"code"`
		Token  string `json:"tenant_access_token"`
		Expire int    `json:"expire"`
	}
	if json.Unmarshal(raw, &parsed) != nil || parsed.Code == nil || *parsed.Code != 0 {
		return "", 0, fmt.Errorf("%w: tenant access token rejected", ErrCredentialInvalid)
	}
	token := strings.TrimSpace(parsed.Token)
	if token == "" {
		return "", 0, fmt.Errorf("%w: tenant access token missing", ErrCredentialInvalid)
	}
	ttl := time.Duration(parsed.Expire) * time.Second
	if ttl <= 0 {
		ttl = 30 * time.Minute
	}
	return token, ttl, nil
}

func fetchTenantScopes(ctx context.Context, client *http.Client, origin, appID, token string) ([]string, bool, error) {
	endpoint := origin + "/open-apis/application/v6/applications/" + url.PathEscape(appID) + "?lang=zh_cn"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, false, ErrProviderUnreachable
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := client.Do(req)
	if err != nil {
		return nil, false, ErrProviderUnreachable
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := safeio.ReadAllLimit(resp.Body, maxResponseBytes)
	if err != nil {
		return nil, false, ErrProviderUnreachable
	}
	return parseTenantScopesResponse(raw)
}

func parseTenantScopesResponse(raw []byte) ([]string, bool, error) {
	var parsed struct {
		Code *int `json:"code"`
		Data struct {
			App struct {
				Scopes []struct {
					Scope      string   `json:"scope"`
					TokenTypes []string `json:"token_types"`
				} `json:"scopes"`
			} `json:"app"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &parsed) != nil || parsed.Code == nil {
		return nil, false, ErrProviderUnreachable
	}
	if *parsed.Code == scopeDeniedCode {
		return nil, false, nil
	}
	if *parsed.Code != 0 {
		return nil, false, ErrProviderUnreachable
	}
	out := make([]string, 0, len(parsed.Data.App.Scopes))
	for _, s := range parsed.Data.App.Scopes {
		name := strings.TrimSpace(s.Scope)
		if name != "" && slices.Contains(s.TokenTypes, "tenant") && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out, true, nil
}
