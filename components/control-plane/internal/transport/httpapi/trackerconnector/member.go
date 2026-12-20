package trackerconnectorhttp

import (
	"context"
	"net/http"

	trackerconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/tracker"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

// listAvailable 返回当前登录用户可用的 enabled 部署级 connector（不含凭据）。
func (h *Handler) listAvailable(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.principal(w, r, false); !ok {
		return
	}
	if h.config.Connectors == nil {
		h.unavailable(w, r)
		return
	}
	items, err := h.config.Connectors.ListAvailable(r.Context())
	if err != nil {
		h.failure(w, r, err)
		return
	}
	response.List(w, r, http.StatusOK, items, len(items))
}

// credentialStatus 返回当前用户的凭据状态；connectorId 为可选过滤条件。
func (h *Handler) credentialStatus(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.principal(w, r, false); !ok {
		return
	}
	if h.config.Connectors == nil {
		h.unavailable(w, r)
		return
	}
	values, err := decode.Query(r, decode.Spec{Fields: []decode.Field{{Name: "connectorId"}}})
	if err != nil {
		h.invalid(w, r)
		return
	}
	items, err := h.config.Connectors.StatusCurrent(r.Context(), values.String("connectorId"))
	if err != nil {
		h.failure(w, r, err)
		return
	}
	response.List(w, r, http.StatusOK, items, len(items))
}

// credentialSet 写入或轮换当前用户的 tracker token；响应只含状态投影，
// 绝不回传 token/密文。
func (h *Handler) credentialSet(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.principal(w, r, false); !ok {
		return
	}
	if h.config.Connectors == nil {
		h.unavailable(w, r)
		return
	}
	var input trackerconnector.SetCredentialRequest
	if !h.json(w, r, &input) {
		return
	}
	item, err := h.config.Connectors.SetCurrent(r.Context(), input)
	h.write(w, r, item, err, false)
}

// credentialDelete 以 revision CAS 删除当前用户的 tracker token。
func (h *Handler) credentialDelete(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.principal(w, r, false); !ok {
		return
	}
	if h.config.Connectors == nil {
		h.unavailable(w, r)
		return
	}
	var input trackerconnector.DeleteCredentialRequest
	if !h.json(w, r, &input) {
		return
	}
	item, err := h.config.Connectors.DeleteCurrent(r.Context(), input)
	h.write(w, r, item, err, false)
}

// getIssue 读取 tracker Issue 元数据。带 workspaceId 时走工作区感知的入口，
// 同时支持 Jira OAuth 授权与 Linear 个人 API Key；不带 workspaceId 时保持
// Linear 的旧行为，Jira 因为授权按工作区归属而返回 400 提示补充参数。
// issue URL 的站点归属由 provider 适配器校验，transport 只校验参数与权限。
func (h *Handler) getIssue(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.principal(w, r, false); !ok {
		return
	}
	if h.config.Connectors == nil {
		h.unavailable(w, r)
		return
	}
	values, err := decode.Query(r, decode.Spec{Fields: []decode.Field{
		{Name: "connectorId", Required: true},
		{Name: "uri", Required: true},
		{Name: "workspaceId"},
	}})
	if err != nil {
		h.invalid(w, r)
		return
	}
	connectorID, issueURL := values.String("connectorId"), values.String("uri")
	if workspaceID := values.String("workspaceId"); workspaceID != "" {
		if _, err = authz.RequireWorkspace(r.Context(), workspaceID); err != nil {
			h.authFailure(w, r, err)
			return
		}
		item, err := h.config.Connectors.GetRemoteIssueForWorkspace(r.Context(), connectorID, workspaceID, issueURL)
		h.writeIssue(w, r, item, err)
		return
	}
	provider, err := h.issueProvider(r.Context(), connectorID)
	if err != nil {
		h.failure(w, r, err)
		return
	}
	if provider == string(trackerconnector.ProviderJira) {
		h.issueWorkspaceRequired(w, r)
		return
	}
	item, err := h.config.Connectors.GetRemoteIssue(r.Context(), connectorID, issueURL)
	h.writeIssue(w, r, item, err)
}

// issueWorkspaceRequired 提示 Jira Issue 查询必须携带 workspaceId：授权按工作区
// 归属，缺省时无法确定使用哪个 Jira 授权。
func (h *Handler) issueWorkspaceRequired(w http.ResponseWriter, r *http.Request) {
	response.Failure(w, r, response.Fault{Status: http.StatusBadRequest, Code: "tracker_connector.workspace_required", Info: "Jira issues require workspaceId so the authorization can be resolved."})
}

// issueProvider 返回 enabled connector 的 provider，用于区分 Jira（必须携带
// workspaceId 才能解析 OAuth 授权）与 Linear（沿用个人 API Key）。未知或禁用的
// connector 返回 ErrNotFound，沿用域错误的 404 语义。
func (h *Handler) issueProvider(ctx context.Context, connectorID string) (string, error) {
	items, err := h.config.Connectors.ListAvailable(ctx)
	if err != nil {
		return "", err
	}
	for _, item := range items {
		if item.ID == connectorID {
			return string(item.Provider), nil
		}
	}
	return "", trackerconnector.ErrNotFound
}

// writeIssue 写出 Issue 读取结果；错误交给统一 failure 映射。
func (h *Handler) writeIssue(w http.ResponseWriter, r *http.Request, item trackerconnector.RemoteIssue, err error) {
	if err != nil {
		h.failure(w, r, err)
		return
	}
	response.OK(w, r, issueView(item))
}
