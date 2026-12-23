package connectorevents

import (
	"context"
	"errors"
	"net/http"
	"strings"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	connevent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/event"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

// IngressView 是 connector-events/ingress 的 data：入口路径、对外地址，以及仅
// 平台管理员可见的签名密钥（Secret 为空时 JSON 里不出现）。
type IngressView struct {
	ConnectorID string `json:"connectorId"`
	Provider    string `json:"provider"`
	Path        string `json:"path"`
	WebhookURL  string `json:"webhookUrl"`
	Secret      string `json:"secret,omitempty"`
}

// ingress 返回某个 (workspace, connector) 的 Webhook 配置：管理员获得 provider
// 侧要填的完整地址与密钥，普通成员只得到地址（与 flow-trigger-get 的密钥规则一致）。
//
// 语义：workspaceId/connectorId 缺失或形状非法 400；调用方不能访问该工作区 403；
// Connector 不存在、已禁用或 provider 暂无事件适配器 404；目录查询失败或管理员
// 请求密钥但部署未配置根密钥 503。
func (h *Handler) ingress(w http.ResponseWriter, r *http.Request) {
	values, err := decode.Query(r, decode.Spec{Fields: []decode.Field{
		{Name: "workspaceId", Required: true},
		{Name: "connectorId", Required: true},
	}})
	if err != nil {
		invalidQuery(w, r)
		return
	}
	workspaceID, connectorID := values.String("workspaceId"), values.String("connectorId")
	path, ok := agentsservice.GlobalConnectorEventIngressTarget(connectorID)
	if !ok {
		invalidQuery(w, r)
		return
	}
	_, err = authz.RequireWorkspace(r.Context(), workspaceID)
	if err != nil {
		authorizationFailure(w, r, err)
		return
	}
	provider, enabled, err := h.resolve(r.Context(), connectorID)
	if err != nil {
		unavailable(w, r)
		return
	}
	if !enabled {
		notFound(w, r)
		return
	}
	baseURL, err := h.publicBaseURL(r.Context())
	if err != nil {
		unavailable(w, r)
		return
	}
	view := IngressView{ConnectorID: connectorID, Provider: provider, Path: path, WebhookURL: strings.TrimRight(baseURL, "/") + path}
	if _, err := authz.RequirePlatformOperator(r.Context()); err == nil {
		secret, err := agentsservice.GlobalConnectorEventSecret(h.config.RootSecret, connectorID, provider)
		if err != nil {
			unavailable(w, r)
			return
		}
		view.Secret = secret
	}
	response.OK(w, r, view)
}

// resolve 查询 Connector 目录，只有启用的、当前有事件适配器的 Connector 才返回
// enabled=true。未知、禁用与没有适配器对调用方是同一个 404 结果。
func (h *Handler) resolve(ctx context.Context, connectorID string) (string, bool, error) {
	if h.config.Connectors == nil {
		return "", false, nil
	}
	provider, enabled, err := h.config.Connectors.ResolveEventConnector(ctx, connectorID)
	if err != nil || !enabled {
		return "", false, err
	}
	if _, known := connevent.Lookup(provider); !known {
		return "", false, nil
	}
	return provider, true, nil
}

// invalidQuery 表示 query 参数缺失、重复或形状不合法（400）。
func invalidQuery(w http.ResponseWriter, r *http.Request) {
	response.Failure(w, r, response.Fault{Status: http.StatusBadRequest, Code: "connector-events.invalid_query", Info: "workspaceId and connectorId are required and must be valid identifiers."})
}

// authorizationFailure 区分未认证（401）与无权访问工作区（403）。
func authorizationFailure(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, authz.ErrUnauthenticated) {
		response.Failure(w, r, response.Fault{Status: http.StatusUnauthorized, Code: "auth.required", Info: "Authentication is required."})
		return
	}
	response.Failure(w, r, response.Fault{Status: http.StatusForbidden, Code: "workspace.access.forbidden", Info: "You cannot access this workspace."})
}

// notFound 表示 Connector 没有可用的事件入口；不区分“不存在”与“已禁用”，
// 避免把部署级 Connector 配置细节暴露给普通成员。
func notFound(w http.ResponseWriter, r *http.Request) {
	response.Failure(w, r, response.Fault{Status: http.StatusNotFound, Code: "connector-events.not_found", Info: "Connector event ingress was not found."})
}

// unavailable 表示部署尚未配置 Connector 入口（根密钥缺失）或目录查询失败（503）。
func unavailable(w http.ResponseWriter, r *http.Request) {
	response.Failure(w, r, response.Fault{Status: http.StatusServiceUnavailable, Code: "connector-events.unavailable", Info: "Connector event ingress is not configured."})
}
