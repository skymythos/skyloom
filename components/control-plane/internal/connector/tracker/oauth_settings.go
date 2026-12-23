package trackerconnector

import (
	"context"
	"net/url"
	"time"
)

// Jira Cloud OAuth 2.0 (3LO) 的默认值与部署配置约束。Atlassian 端点与 scope 见
// output/connector-events-recon/external-apis.md §C4：authorize/token 在
// auth.atlassian.com，REST 调用经 api.atlassian.com/ex/jira/{cloudId}，读取 issue
// 需要 read:jira-work，自动续期需要 offline_access。
const (
	jiraAuthorizeURL           = "https://auth.atlassian.com/authorize"
	jiraOAuthExchangeURL       = "https://auth.atlassian.com/oauth/token"
	jiraAccessibleResourcesURL = "https://api.atlassian.com/oauth/token/accessible-resources"
	// jiraOAuthAudience 是 3LO 授权请求的固定 audience。
	jiraOAuthAudience = "api.atlassian.com"
	// jiraOAuthScopes 是最小 scope：读 issue 与 refresh token。动态 webhook 的
	// manage:jira-webhook 属于后续阶段，本轮不申请。
	jiraOAuthScopes = "read:jira-work offline_access"
	// oauthTransactionTTL 是一次 OAuth 授权事务的有效期；超时必须重新发起。
	oauthTransactionTTL = 10 * time.Minute
	// oauthRefreshSkew 是提前刷新窗口，避免临界过期 token 被用于请求。
	oauthRefreshSkew   = time.Minute
	oauthStateBytes    = 32
	oauthVerifierBytes = 32
	// oauthMaxTokenResponse 限制 token/资源端点响应体，防止异常响应耗尽内存。
	oauthMaxTokenResponse = 1 << 20
	oauthMaxReturnToBytes = 512
	oauthMaxStateBytes    = 512
	oauthMaxCodeBytes     = 4096
)

// OAuthSettings 是部署级 Jira OAuth 2.0 配置。RedirectURI 指向 P5b 注册的
// callback（例如 https://<public-base>/api/v1/tracker-connectors/oauth/callback），
// 由部署管理员配置；空值时 BeginAuthorization 返回 ErrUnavailable。Atlassian
// 端点默认取公开地址，测试可替换为 httptest server。
type OAuthSettings struct {
	RedirectURI            string
	ResolveRedirectURI     func(context.Context) (string, error)
	AuthorizeURL           string
	TokenURL               string
	AccessibleResourcesURL string
	// JiraAPIBaseURL 是 Jira REST 基地址前缀，最终请求为
	// <JiraAPIBaseURL>/<cloudId>/rest/api/3/...；默认 api.atlassian.com/ex/jira。
	JiraAPIBaseURL string
}

// defaultOAuthSettings 返回生产默认配置；RedirectURI 必须由部署显式提供。
func defaultOAuthSettings() OAuthSettings {
	return OAuthSettings{
		AuthorizeURL:           jiraAuthorizeURL,
		TokenURL:               jiraOAuthExchangeURL,
		AccessibleResourcesURL: jiraAccessibleResourcesURL,
		JiraAPIBaseURL:         jiraDefaultAPIBaseURL,
	}
}

// withDefaults 用 Atlassian 公开端点补齐空字段，保留部署提供的 RedirectURI。
func (s OAuthSettings) withDefaults() OAuthSettings {
	defaults := defaultOAuthSettings()
	if s.AuthorizeURL == "" {
		s.AuthorizeURL = defaults.AuthorizeURL
	}
	if s.TokenURL == "" {
		s.TokenURL = defaults.TokenURL
	}
	if s.AccessibleResourcesURL == "" {
		s.AccessibleResourcesURL = defaults.AccessibleResourcesURL
	}
	if s.JiraAPIBaseURL == "" {
		s.JiraAPIBaseURL = defaults.JiraAPIBaseURL
	}
	return s
}

// WithOAuthSettings 注入部署级 Jira OAuth 配置，并按 JiraAPIBaseURL 重建
// provider 表。空字段回退 Atlassian 默认端点；测试可把各端点指向 httptest。
//
// 输入：settings.RedirectURI 为 callback 绝对地址（可为空，此时 Begin 返回
// ErrUnavailable）；其余字段为空时使用默认值。
// 输出：后续 Begin/Complete/Refresh 使用该配置；不修改已持久化的配置/授权。
func WithOAuthSettings(settings OAuthSettings) ServiceOption {
	return func(registry *Registry) {
		registry.oauth = settings.withDefaults()
		registry.rebuildProviders()
	}
}

// rebuildProviders 按当前 HTTP 客户端与 OAuth 配置重建 provider 表；Jira 的 REST
// 基地址来自部署配置，测试因此可以把该前缀指向 httptest server。
func (r *Registry) rebuildProviders() {
	r.providers = defaultProviderAdapters(r.client)
	r.providers[ProviderJira] = newJiraProvider(r.client, r.oauth.JiraAPIBaseURL)
}

// validOAuthEndpoint 校验 OAuth 端点是非空的 http(s) 绝对地址。生产配置使用
// https；测试用 http httptest，因此这里只要求 http/https 与合法 host。
func validOAuthEndpoint(value string) bool {
	parsed, err := url.Parse(value)
	return err == nil && (parsed.Scheme == "https" || parsed.Scheme == "http") && parsed.Host != "" && parsed.User == nil
}
