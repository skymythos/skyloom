package connectorevents

import (
	"errors"
	"net/http"
	"sort"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	connevent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/event"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

// 就绪原因码是稳定机器码，前端映射 i18n；不能透传仓储或 provider 的原始错误。
const (
	// ConnectorReasonDisabled 表示 Connector 在部署级目录中被停用。
	ConnectorReasonDisabled = "disabled"
	// ConnectorReasonWebhookDisabled 表示部署级 Webhook 开关关闭。
	ConnectorReasonWebhookDisabled = "webhook_disabled"
	// ConnectorReasonNotConfigured 表示 Connector 已启用，但当前派生密钥还没有
	// 通过验签的投递证据（或部署缺少事件入口根密钥）。
	ConnectorReasonNotConfigured = "not_configured"
)

// ConnectorReadiness 是一个受支持事件来源的安全投影。它不含 Webhook URL、
// 签名密钥或任何 provider 原始错误。
type ConnectorReadiness struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Provider string `json:"provider"`
	Ready    bool   `json:"ready"`
	Reason   string `json:"reason,omitempty"`
}

// ConnectorsView 是 connector-events/connectors 的 data。
type ConnectorsView struct {
	Connectors []ConnectorReadiness `json:"connectors"`
}

// connectorsReadiness 返回当前工作区可选的 Connector 及其就绪状态。
//
// 就绪要求同时满足：Connector 和全局 Webhook 设置均启用；provider 有事件适配器；
// 部署配置了事件入口根密钥；当前全局 (connector, provider) 派生密钥的指纹与最近一次
// 全局验签投递记录一致。根密钥轮换后旧记录不再匹配，因此不会错误地保持 ready。
//
// 语义：workspaceId 缺失或非法 400；未认证 401；非工作区成员 403；目录或验证
// 证据查询失败 503。响应可能为空数组，但不会返回 null。
func (h *Handler) connectorsReadiness(w http.ResponseWriter, r *http.Request) {
	values, err := decode.Query(r, decode.Spec{Fields: []decode.Field{
		{Name: "workspaceId", Required: true},
	}})
	if err != nil {
		invalidQuery(w, r)
		return
	}
	workspaceID := values.String("workspaceId")
	if _, err = authz.RequireWorkspace(r.Context(), workspaceID); err != nil {
		authorizationFailure(w, r, err)
		return
	}
	if h.config.Sources == nil || h.config.Evidence == nil || h.config.Settings == nil {
		unavailable(w, r)
		return
	}
	sources, err := h.config.Sources.ListEventSources(r.Context())
	if err != nil {
		unavailable(w, r)
		return
	}
	view := ConnectorsView{Connectors: make([]ConnectorReadiness, 0, len(sources))}
	for _, source := range sources {
		if _, known := connevent.Lookup(source.Provider); !known {
			continue
		}
		item := ConnectorReadiness{ID: source.ID, Name: source.Name, Provider: source.Provider}
		reason, err := h.readinessReason(r, source)
		if err != nil {
			unavailable(w, r)
			return
		}
		item.Ready = reason == ""
		item.Reason = reason
		view.Connectors = append(view.Connectors, item)
	}
	sort.Slice(view.Connectors, func(i, j int) bool { return view.Connectors[i].ID < view.Connectors[j].ID })
	response.OK(w, r, view)
}

// readinessReason 返回一个来源不可用的稳定原因码，可用时返回空字符串。
func (h *Handler) readinessReason(r *http.Request, source ConnectorSource) (string, error) {
	if !source.Enabled {
		return ConnectorReasonDisabled, nil
	}
	settings, err := h.config.Settings.WebhookSettings(r.Context(), source.ID)
	if err != nil {
		return "", err
	}
	if !settings.Enabled {
		return ConnectorReasonWebhookDisabled, nil
	}
	secret, err := agentsservice.GlobalConnectorEventSecret(h.config.RootSecret, source.ID, source.Provider)
	if errors.Is(err, agentsservice.ErrUnavailable) {
		return ConnectorReasonNotConfigured, nil
	}
	if err != nil {
		return "", err
	}
	verification, found, err := h.config.Evidence.ConnectorEventVerification(r.Context(), agentsservice.GlobalConnectorEventScope, source.ID)
	if err != nil {
		return "", err
	}
	if !found || verification.Provider != source.Provider ||
		verification.SecretFingerprint != agentsservice.ConnectorEventSecretFingerprint(secret) {
		return ConnectorReasonNotConfigured, nil
	}
	return "", nil
}
