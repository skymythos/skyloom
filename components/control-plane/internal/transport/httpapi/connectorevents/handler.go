// Package connectorevents 提供 Connector 事件目录、就绪状态和部署级 Webhook 设置。
package connectorevents

import (
	"context"
	"net/http"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/webhookconfig"
)

// PathPrefix 是 Connector 事件管理 API 的路径前缀，bootstrap 用它注册路由。
const PathPrefix = "/api/v1/connector-events/"

// ConnectorLookup 是解析部署级 Connector 的只读端口。bootstrap 用
// gitconnector.Registry.DescribeEnabled 实现它，所以 transport 不依赖 connector/git。
//
// 未知的 Connector 返回 ("", false, nil)；已禁用的 Connector 仍返回 provider。仓储错误由 handler
// 映射为 503，避免把内部故障伪装成“不存在”。
type ConnectorLookup interface {
	ResolveEventConnector(ctx context.Context, connectorID string) (provider string, enabled bool, err error)
}

// ConnectorSource 是事件触发器选择器需要的 Connector 安全投影。它由 bootstrap
// 把 Git/tracker 两类部署级目录合并后提供，只含名称、provider 与启用状态。
type ConnectorSource struct {
	ID       string
	Name     string
	Provider string
	Enabled  bool
}

// SourceLister 返回全部受支持的部署级 Connector（含 disabled）。
//
// 未知/不支持的 provider 由 handler 过滤；仓储错误映射为 503，不伪装成空目录。
type SourceLister interface {
	ListEventSources(ctx context.Context) ([]ConnectorSource, error)
}

// VerificationLookup 读取某个 (workspace, connector) 最近一次成功验签的配置证据。
// 没有证据时 found=false；仓储错误原样返回，由 handler 映射为 503。
type VerificationLookup interface {
	ConnectorEventVerification(ctx context.Context, workspaceID, connectorID string) (agentsservice.ConnectorEventVerification, bool, error)
}

// SettingsStore 读取和原子保存部署级 Connector Webhook 开关。
type SettingsStore interface {
	WebhookSettings(context.Context, string) (agentsservice.ConnectorWebhookSettings, error)
	SaveWebhookSettings(context.Context, string, bool, uint64) (agentsservice.ConnectorWebhookSettings, error)
}

// ServiceSettingsStore 维护平台公网地址，GET 与所有回调投影每次读取同一个持久化来源。
type ServiceSettingsStore interface {
	Get(context.Context) (webhookconfig.Config, error)
	Save(context.Context, string, string, uint64) (webhookconfig.Config, error)
}

// Config 是事件 API 的依赖；PublicBaseURL 仅供无持久化仓储的独立调用方注入。
// 生产使用 ServiceSettings，仓储读取失败返回 503，不回退到静态地址。
type Config struct {
	ServiceSettings ServiceSettingsStore
	Settings        SettingsStore
	ListenAddress   string
	Connectors      ConnectorLookup
	Sources         SourceLister
	Evidence        VerificationLookup
	RootSecret      string
	PublicBaseURL   string
}

// Handler 实现 Connector 事件目录、入口描述与平台 Webhook 设置操作。它由 bootstrap 注册在
// 认证中间件之后，principal 只来自认证中间件。
type Handler struct{ config Config }

// New 返回一个 Handler。config 中的依赖可以为空：Connector 目录为空时
// ingress 返回 404，根密钥为空时管理员请求得到 503，都不会 panic。
func New(config Config) *Handler { return &Handler{config: config} }

// Paths 返回本 handler 的完整路由清单，供 bootstrap 的顶层 mux 注册。
func (h *Handler) Paths() []string {
	return []string{PathPrefix + "catalog", PathPrefix + "connectors", PathPrefix + "ingress", PathPrefix + "admin-get", PathPrefix + "admin-save", PathPrefix + "service"}
}

// ServeHTTP 按“方法 + 完整路径”分发。未知路径与方法返回 404（与其他
// transport/httpapi 域 handler 一致），已知路径的非法参数由具体操作返回 400。
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.Method + " " + r.URL.Path {
	case http.MethodGet + " " + PathPrefix + "catalog":
		h.catalog(w, r)
	case http.MethodGet + " " + PathPrefix + "connectors":
		h.connectorsReadiness(w, r)
	case http.MethodGet + " " + PathPrefix + "ingress":
		h.ingress(w, r)
	case http.MethodGet + " " + PathPrefix + "admin-get":
		h.adminGet(w, r)
	case http.MethodPost + " " + PathPrefix + "admin-save":
		h.adminSave(w, r)
	case http.MethodGet + " " + PathPrefix + "service":
		h.service(w, r)
	case http.MethodPost + " " + PathPrefix + "service":
		h.saveService(w, r)
	default:
		http.NotFound(w, r)
	}
}
