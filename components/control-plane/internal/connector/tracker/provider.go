package trackerconnector

import (
	"context"
	"net/http"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

// HTTPClient 是 provider 适配器使用的最小 HTTP 合同；生产装配注入带超时的
// 客户端，测试注入 httptest.Server.Client()，避免真实外网请求。
type HTTPClient interface {
	Do(*http.Request) (*http.Response, error)
}

// ProviderAdapter 是 tracker provider 的扩展合同：定义默认站点、Issue URL
// 校验与只读 Issue 查询。P5 增加 Jira 时实现本接口并注册到
// providerFactories，同时新增迁移放开 tracker_connectors.provider 约束。
type ProviderAdapter interface {
	// ID 返回持久化与 API 使用的 provider 标识。
	ID() Provider
	// DefaultBaseURL 返回未显式配置站点时的默认 web 站点地址。
	DefaultBaseURL() string
	// DefaultAPIBaseURL 返回未显式配置 API 地址时的默认 GraphQL/REST 端点。
	DefaultAPIBaseURL() string
	// ValidateIssueURL 校验 issue URL 属于 connector 站点并返回 issue key 与
	// 去掉 slug 后的 canonical web URL；URL 不合法时返回 ErrInvalid。
	ValidateIssueURL(connector Connector, rawURL string) (key, canonicalURL string, err error)
	// GetIssue 用已解密的凭据读取 issue 元数据；凭据被拒、远端不可用与
	// issue 不存在分别返回 ErrRemoteUnauthorized/ErrRemoteUnavailable/
	// ErrRemoteIssueNotFound。
	GetIssue(ctx context.Context, credential ResolvedCredential, issueURL string) (RemoteIssue, error)
}

// providerFactories 是已编译进二进制的 provider 适配器构造器。新增 provider
// 时在这里追加一行即可，业务层只依赖 ProviderAdapter 接口。Jira 的 REST 基地址
// 由部署配置（JiraAPIBaseURL）在 Registry.rebuildProviders 中覆盖默认值。
var providerFactories = []func(HTTPClient) ProviderAdapter{
	func(client HTTPClient) ProviderAdapter { return NewLinearProvider(client) },
	func(client HTTPClient) ProviderAdapter { return NewJiraProvider(client) },
}

// defaultProviderAdapters 按构造器生成 provider 表，键为适配器自报的 ID。
func defaultProviderAdapters(client HTTPClient) map[Provider]ProviderAdapter {
	providers := make(map[Provider]ProviderAdapter, len(providerFactories))
	for _, factory := range providerFactories {
		adapter := factory(client)
		providers[adapter.ID()] = adapter
	}
	return providers
}

// defaultHTTPClient 与 git connector 保持一致的超时策略；15 秒覆盖 Linear
// GraphQL 的正常往返并限制挂起连接占用。
func defaultHTTPClient() HTTPClient {
	return safehttp.New(15 * time.Second)
}
