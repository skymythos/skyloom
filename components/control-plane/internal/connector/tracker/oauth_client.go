package trackerconnector

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// 本文件实现 Jira Cloud OAuth 2.0 (3LO) 的最小 HTTP 客户端：authorization_code
// 交换、refresh_token 轮换与 accessible-resources 发现。端点来自部署配置
// （默认 Atlassian 公开地址），测试注入 httptest server；不访问其它地址。

// oauthTokenSet 是 token 响应在持久化前的内部形态，access/refresh token 与到期
// 时间一起加密保存。
type oauthTokenSet struct {
	AccessToken  string    `json:"accessToken"`
	RefreshToken string    `json:"refreshToken"`
	TokenType    string    `json:"tokenType"`
	Scope        string    `json:"scope"`
	ExpiresAt    time.Time `json:"expiresAt"`
}

// oauthTokenResponse 是 token 端点原始 JSON；Atlassian 用 error 报告
// invalid_grant/invalid_client 等失败。
type oauthTokenResponse struct {
	AccessToken      string `json:"access_token"`
	RefreshToken     string `json:"refresh_token"`
	TokenType        string `json:"token_type"`
	Scope            string `json:"scope"`
	ExpiresIn        int64  `json:"expires_in"`
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

// atlassianResource 是 accessible-resources 返回的一个可访问站点。
type atlassianResource struct {
	ID     string   `json:"id"`
	URL    string   `json:"url"`
	Name   string   `json:"name"`
	Scopes []string `json:"scopes"`
}

// exchangeAuthorizationCode 用授权码 + PKCE verifier 交换 token 集合。
func (r *Registry) exchangeAuthorizationCode(ctx context.Context, config OAuthAppConfig, code, redirectURI, verifier string) (oauthTokenSet, error) {
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	form.Set("code_verifier", verifier)
	return r.requestOAuthToken(ctx, config, form)
}

// refreshAccessToken 用 refresh token 换取新 token 集合（Atlassian 轮换 refresh
// token，旧值立即失效；保存失败时新 token 也不会被使用）。
func (r *Registry) refreshAccessToken(ctx context.Context, config OAuthAppConfig, refreshToken string) (oauthTokenSet, error) {
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", refreshToken)
	return r.requestOAuthToken(ctx, config, form)
}

// requestOAuthToken 向 token 端点发送 form 请求，client_id/client_secret 走
// HTTP Basic 认证。成功返回未持久化的 token 集合。
func (r *Registry) requestOAuthToken(ctx context.Context, config OAuthAppConfig, form url.Values) (oauthTokenSet, error) {
	endpoint := r.oauth.TokenURL
	if !validOAuthEndpoint(endpoint) || config.ClientID == "" || config.ClientSecret == "" {
		return oauthTokenSet{}, ErrUnavailable
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return oauthTokenSet{}, ErrUnavailable
	}
	request.SetBasicAuth(config.ClientID, config.ClientSecret)
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Accept", "application/json")
	response, err := r.client.Do(request)
	if err != nil {
		return oauthTokenSet{}, fmt.Errorf("%w: %w", ErrRemoteUnavailable, err)
	}
	defer func() { _ = response.Body.Close() }()
	payload, err := decodeOAuthResponse(response, r.now().UTC())
	if err != nil {
		return oauthTokenSet{}, err
	}
	return payload, nil
}

// decodeOAuthResponse 读取 token 响应并映射错误：400/401/403（invalid_grant、
// invalid_client 等）→ ErrRemoteUnauthorized；其它非 200/超限/非法 JSON →
// ErrRemoteUnavailable。expires_in 缺失或非正数视为异常响应。
func decodeOAuthResponse(response *http.Response, now time.Time) (oauthTokenSet, error) {
	raw, err := readLimitedBody(response.Body, oauthMaxTokenResponse)
	if err != nil {
		return oauthTokenSet{}, err
	}
	var payload oauthTokenResponse
	_ = json.Unmarshal(raw, &payload)
	switch response.StatusCode {
	case http.StatusOK:
		return tokenSetFromResponse(payload, now)
	case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden:
		return oauthTokenSet{}, ErrRemoteUnauthorized
	default:
		return oauthTokenSet{}, fmt.Errorf("%w: token endpoint returned %s", ErrRemoteUnavailable, response.Status)
	}
}

// tokenSetFromResponse 校验 token 响应并组装内部 token 集合。
func tokenSetFromResponse(payload oauthTokenResponse, now time.Time) (oauthTokenSet, error) {
	if strings.TrimSpace(payload.Error) != "" {
		return oauthTokenSet{}, fmt.Errorf("%w: token endpoint returned %s", ErrRemoteUnauthorized, payload.Error)
	}
	access := strings.TrimSpace(payload.AccessToken)
	if access == "" || payload.ExpiresIn <= 0 {
		return oauthTokenSet{}, fmt.Errorf("%w: token endpoint returned an incomplete token", ErrRemoteUnavailable)
	}
	return oauthTokenSet{
		AccessToken:  access,
		RefreshToken: strings.TrimSpace(payload.RefreshToken),
		TokenType:    strings.TrimSpace(payload.TokenType),
		Scope:        strings.TrimSpace(payload.Scope),
		ExpiresAt:    now.Add(time.Duration(payload.ExpiresIn) * time.Second),
	}, nil
}

// accessibleResources 用 access token 查询用户可访问的 Atlassian 站点。
func (r *Registry) accessibleResources(ctx context.Context, accessToken string) ([]atlassianResource, error) {
	endpoint := r.oauth.AccessibleResourcesURL
	if !validOAuthEndpoint(endpoint) || accessToken == "" {
		return nil, ErrUnavailable
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, ErrUnavailable
	}
	request.Header.Set("Authorization", "Bearer "+accessToken)
	request.Header.Set("Accept", "application/json")
	response, err := r.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRemoteUnavailable, err)
	}
	defer func() { _ = response.Body.Close() }()
	raw, err := readLimitedBody(response.Body, oauthMaxTokenResponse)
	if err != nil {
		return nil, err
	}
	switch response.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, ErrRemoteUnauthorized
	default:
		return nil, fmt.Errorf("%w: accessible resources returned %s", ErrRemoteUnavailable, response.Status)
	}
	resources := []atlassianResource{}
	if err = json.Unmarshal(raw, &resources); err != nil {
		return nil, fmt.Errorf("%w: invalid accessible resources response", ErrRemoteUnavailable)
	}
	return resources, nil
}

// pickAccessibleResource 从可访问站点中选择与部署级站点同 authority 的资源，
// 并返回其 cloud id。没有匹配项说明用户授权的是另一个 Jira 站点，按凭据被拒处理。
func pickAccessibleResource(resources []atlassianResource, baseURL string) (atlassianResource, error) {
	base, err := jiraSiteBase(baseURL)
	if err != nil {
		return atlassianResource{}, err
	}
	for _, resource := range resources {
		cloudID := strings.TrimSpace(resource.ID)
		if !jiraCloudIDPattern.MatchString(cloudID) || len(cloudID) > jiraCloudIDLimit {
			continue
		}
		resourceURL, parseErr := url.Parse(strings.TrimSpace(resource.URL))
		if parseErr != nil || !validHTTPSAuthorityURL(resourceURL) {
			continue
		}
		if canonicalAuthority(resourceURL) == canonicalAuthority(base) {
			resource.ID = cloudID
			return resource, nil
		}
	}
	return atlassianResource{}, ErrRemoteUnauthorized
}

// readLimitedBody 读取响应体并检查大小上限；超限/读取失败统一映射为
// ErrRemoteUnavailable。
func readLimitedBody(body io.Reader, limit int64) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("%w: failed to read response", ErrRemoteUnavailable)
	}
	if int64(len(raw)) > limit {
		return nil, fmt.Errorf("%w: response exceeded %d bytes", ErrRemoteUnavailable, limit)
	}
	return raw, nil
}

// jwtSubject 尽力从 access token 的 JWT payload 中取 sub（Jira account id）；
// token 不是 JWT 或格式异常时返回空串。它不是鉴权依据，只用于状态展示。
func jwtSubject(token string) string {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return ""
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var claims struct {
		Subject string `json:"sub"`
	}
	if err = json.Unmarshal(raw, &claims); err != nil || len(claims.Subject) > 200 {
		return ""
	}
	return claims.Subject
}

// oauthScopes 把空格分隔的 scope 字符串拆成切片，保持原顺序。
func oauthScopes(value string) []string {
	return strings.Fields(strings.TrimSpace(value))
}
