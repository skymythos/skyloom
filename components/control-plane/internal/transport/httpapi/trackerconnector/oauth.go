package trackerconnectorhttp

import (
	"net/http"
	"net/url"
	"strings"

	trackerconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/tracker"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

// oauthBeginRequest 是发起 Jira OAuth 授权的输入；returnTo 只能是站内绝对路径，
// 由域服务校验并在 callback 后回跳。
type oauthBeginRequest struct {
	ConnectorID string `json:"connectorId"`
	WorkspaceID string `json:"workspaceId"`
	ReturnTo    string `json:"returnTo,omitempty"`
}

// oauthWorkspaceRequest 是 refresh 的输入：授权按 (user, connector, workspace) 归属。
type oauthWorkspaceRequest struct {
	ConnectorID string `json:"connectorId"`
	WorkspaceID string `json:"workspaceId"`
}

// oauthRevokeRequest 以 revision CAS 撤销当前用户的 Jira 授权。
type oauthRevokeRequest struct {
	ConnectorID      string `json:"connectorId"`
	WorkspaceID      string `json:"workspaceId"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

// oauthBegin 发起 Atlassian 3LO 授权，返回浏览器要打开的 authorizationUrl。
// transport 先校验工作区访问权，域服务再从 context 复验用户、connector 与
// OAuth app 配置；未配置 callback/redirect URI 时返回 503。
func (h *Handler) oauthBegin(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.principal(w, r, false); !ok {
		return
	}
	if h.config.Connectors == nil {
		h.unavailable(w, r)
		return
	}
	var input oauthBeginRequest
	if !h.json(w, r, &input) {
		return
	}
	if _, err := authz.RequireWorkspace(r.Context(), input.WorkspaceID); err != nil {
		h.authFailure(w, r, err)
		return
	}
	begin, err := h.config.Connectors.BeginAuthorization(r.Context(), input.ConnectorID, input.WorkspaceID, input.ReturnTo)
	h.write(w, r, begin, err, false)
}

// oauthStatus 返回当前用户在指定 connector/workspace 的授权状态；未授权不是错误
// （authorized=false），前端据此显示“连接/重新授权”。
func (h *Handler) oauthStatus(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.principal(w, r, false); !ok {
		return
	}
	if h.config.Connectors == nil {
		h.unavailable(w, r)
		return
	}
	values, err := decode.Query(r, decode.Spec{Fields: []decode.Field{
		{Name: "connectorId", Required: true},
		{Name: "workspaceId", Required: true},
	}})
	if err != nil {
		h.invalid(w, r)
		return
	}
	if _, err = authz.RequireWorkspace(r.Context(), values.String("workspaceId")); err != nil {
		h.authFailure(w, r, err)
		return
	}
	status, err := h.config.Connectors.GrantStatus(r.Context(), values.String("connectorId"), values.String("workspaceId"))
	h.write(w, r, status, err, false)
}

// oauthRefresh 立即用 refresh token 轮换授权；refresh token 由 Atlassian 轮换，
// 成功后旧值失效。provider 拒绝时返回 401 提示重新授权。
func (h *Handler) oauthRefresh(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.principal(w, r, false); !ok {
		return
	}
	if h.config.Connectors == nil {
		h.unavailable(w, r)
		return
	}
	var input oauthWorkspaceRequest
	if !h.json(w, r, &input) {
		return
	}
	if _, err := authz.RequireWorkspace(r.Context(), input.WorkspaceID); err != nil {
		h.authFailure(w, r, err)
		return
	}
	status, err := h.config.Connectors.RefreshGrant(r.Context(), input.ConnectorID, input.WorkspaceID)
	h.write(w, r, status, err, false)
}

// oauthRevoke 以 revision CAS 删除当前用户的授权；expectedRevision=0 由域服务
// 拒绝（400），revision 过期返回 409。
func (h *Handler) oauthRevoke(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.principal(w, r, false); !ok {
		return
	}
	if h.config.Connectors == nil {
		h.unavailable(w, r)
		return
	}
	var input oauthRevokeRequest
	if !h.json(w, r, &input) {
		return
	}
	if _, err := authz.RequireWorkspace(r.Context(), input.WorkspaceID); err != nil {
		h.authFailure(w, r, err)
		return
	}
	if err := h.config.Connectors.RevokeGrant(r.Context(), input.ConnectorID, input.WorkspaceID, input.ExpectedRevision); err != nil {
		h.failure(w, r, err)
		return
	}
	response.OK(w, r, map[string]bool{"revoked": true})
}

// adminOAuthConfig 返回部署级 Jira OAuth app 配置状态；不含 client secret。
func (h *Handler) adminOAuthConfig(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.principal(w, r, true); !ok {
		return
	}
	if h.config.Connectors == nil {
		h.unavailable(w, r)
		return
	}
	values, err := decode.Query(r, decode.Spec{Fields: []decode.Field{{Name: "connectorId", Required: true}}})
	if err != nil {
		h.invalid(w, r)
		return
	}
	status, err := h.config.Connectors.OAuthConfigStatus(r.Context(), values.String("connectorId"))
	h.write(w, r, status, err, false)
}

// adminOAuthConfigSave 保存或轮换部署级 Jira OAuth app 配置；client secret 只写
// 不读，响应只有 secretConfigured/revision/updatedAt。
func (h *Handler) adminOAuthConfigSave(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.principal(w, r, true); !ok {
		return
	}
	if h.config.Connectors == nil {
		h.unavailable(w, r)
		return
	}
	var input trackerconnector.SaveOAuthConfigRequest
	if !h.json(w, r, &input) {
		return
	}
	status, err := h.config.Connectors.SaveOAuthConfig(r.Context(), input)
	h.write(w, r, status, err, false)
}

// OAuthCallback 处理 Atlassian 的公开回跳。它不需要登录会话：一次性 state 事务
// 已经绑定 connector、用户与工作区，域服务据此消费 state 并保存授权。
//
// 成功与可定位的失败都 302 回到发起页（state 里的 returnTo），附加
// trackerAuthorization=ok|error 与 connectorId；state 缺失/未知/已消费时返回
// 401 中立信封，不泄露内部错误或跳转到外部站点。
func (h *Handler) OAuthCallback(w http.ResponseWriter, r *http.Request) {
	if h.config.Connectors == nil {
		h.unavailable(w, r)
		return
	}
	query := r.URL.Query()
	if len(query["state"]) != 1 || query.Get("state") == "" {
		oauthCallbackInvalid(w, r)
		return
	}
	code := query.Get("code")
	if query.Get("error") != "" {
		// 用户在同意页取消或 provider 回传错误：用空 code 消费事务，只做回跳。
		code = ""
	}
	result, err := h.config.Connectors.FinishAuthorizationCallback(r.Context(), query.Get("state"), code)
	if err != nil {
		if result.ReturnTo != "" {
			http.Redirect(w, r, oauthRedirectURL(result.ReturnTo, result.ConnectorID, false), http.StatusFound)
			return
		}
		oauthCallbackInvalid(w, r)
		return
	}
	if h.config.OnOAuthAuthorized != nil {
		h.config.OnOAuthAuthorized(result)
	}
	http.Redirect(w, r, oauthRedirectURL(result.ReturnTo, result.ConnectorID, true), http.StatusFound)
}

// oauthCallbackInvalid 是 callback 的中立失败响应：不说明 state 为什么无效，
// 避免向未认证调用方泄露事务或 provider 细节。
func oauthCallbackInvalid(w http.ResponseWriter, r *http.Request) {
	response.Failure(w, r, response.Fault{Status: http.StatusUnauthorized, Code: "tracker_connector.oauth_callback_invalid", Info: "The authorization callback could not be completed."})
}

// oauthRedirectURL 把浏览器送回发起页并附加授权结果。returnTo 不是合法的站内
// 绝对路径时回退到 "/"；结果参数由调用方覆盖，保留发起页原有 query 与 fragment。
func oauthRedirectURL(returnTo, connectorID string, approved bool) string {
	parsed, ok := safeOAuthReturnTo(returnTo)
	if !ok {
		parsed, _ = url.Parse("/")
	}
	query := parsed.Query()
	if approved {
		query.Set("trackerAuthorization", "ok")
	} else {
		query.Set("trackerAuthorization", "error")
	}
	if connectorID != "" {
		query.Set("connectorId", connectorID)
	}
	parsed.RawQuery = query.Encode()
	return parsed.String()
}

// safeOAuthReturnTo 只接受站内绝对路径：以单个 "/" 开头、≤512 字节、无控制字符，
// 拒绝 "//evil.example"、绝对 URL 与反斜杠变体。返回解析后的 URL 供附加 query。
func safeOAuthReturnTo(value string) (*url.URL, bool) {
	if !validOAuthReturnToShape(value) {
		return nil, false
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "" || parsed.Host != "" || parsed.User != nil {
		return nil, false
	}
	return parsed, true
}

// validOAuthReturnToShape 校验站内路径的字面形状；URL 解析在 safeOAuthReturnTo 中完成。
func validOAuthReturnToShape(value string) bool {
	if value == "" || len(value) > 512 || strings.TrimSpace(value) != value {
		return false
	}
	if !strings.HasPrefix(value, "/") || strings.HasPrefix(value, "//") || strings.HasPrefix(value, "/\\") {
		return false
	}
	return !strings.ContainsFunc(value, func(r rune) bool { return r < 0x20 || r == 0x7f })
}
