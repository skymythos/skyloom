package trackerconnectorhttp

import (
	"errors"
	"net/http"

	trackerconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/tracker"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

// failure 把 tracker 域错误映射为稳定的 HTTP 状态与错误码。映射选择：
//   - ErrSecretUnavailable → 412：用户尚未配置凭据，或 connector 定义变化后
//     旧密文失效；这是“前置条件不满足”，前端据此弹凭据表单/重新授权，而
//     revision 冲突（需刷新后重试）保留给 409。
//   - ErrRemoteUnauthorized → 401：Linear 拒绝个人 token，用户需要重新授权；
//     用 403 会被前端误读为“Fusion 权限不足”并跳转权限页，因此选 401。
//   - ErrRemoteUnavailable → 502：provider 基础设施故障，可重试。
//   - ErrRemoteIssueNotFound → 404：URL 合法但 provider 无此 Issue。
//   - ErrUnavailable → 503：部署尚未配置 OAuth callback/redirect URI 或加密密钥，
//     属于部署能力缺失，不是用户操作错误。
func (h *Handler) failure(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, trackerconnector.ErrForbidden):
		response.Failure(w, r, response.Fault{Status: http.StatusForbidden, Code: "auth.forbidden", Info: "Access is forbidden."})
	case errors.Is(err, trackerconnector.ErrNotFound):
		response.Failure(w, r, response.Fault{Status: http.StatusNotFound, Code: "tracker_connector.not_found", Info: "Tracker connector was not found."})
	case errors.Is(err, trackerconnector.ErrRemoteIssueNotFound):
		response.Failure(w, r, response.Fault{Status: http.StatusNotFound, Code: "tracker_connector.remote_issue_not_found", Info: "The tracker issue was not found."})
	case errors.Is(err, trackerconnector.ErrRevisionConflict):
		response.Failure(w, r, response.Fault{Status: http.StatusConflict, Code: "tracker_connector.revision_conflict", Info: "Tracker connector or credential changed; refresh and retry."})
	case errors.Is(err, trackerconnector.ErrSecretUnavailable):
		response.Failure(w, r, response.Fault{Status: http.StatusPreconditionFailed, Code: "tracker_connector.credential_unavailable", Info: "Configure a tracker credential or reauthorize the connector."})
	case errors.Is(err, trackerconnector.ErrRemoteUnauthorized):
		response.Failure(w, r, response.Fault{Status: http.StatusUnauthorized, Code: "tracker_connector.remote_unauthorized", Info: "The tracker provider rejected the credential; reauthorize the connector."})
	case errors.Is(err, trackerconnector.ErrRemoteUnavailable):
		response.Failure(w, r, response.Fault{Status: http.StatusBadGateway, Code: "tracker_connector.remote_unavailable", Info: "The tracker provider is unavailable; retry later."})
	case errors.Is(err, trackerconnector.ErrUnavailable):
		response.Failure(w, r, response.Fault{Status: http.StatusServiceUnavailable, Code: "tracker_connector.unavailable", Info: "Tracker OAuth is not configured for this deployment."})
	case errors.Is(err, trackerconnector.ErrInvalid):
		h.invalid(w, r)
	default:
		response.Failure(w, r, response.Fault{Status: http.StatusInternalServerError, Code: "tracker_connector.operation_failed", Info: "Tracker connector operation failed."})
	}
}
