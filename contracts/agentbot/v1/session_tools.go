package agentbotv1

import (
	"net/url"
	"strings"
)

const (
	SessionToolsVersion                     = 1
	SessionToolsProjectVersion              = 2
	SessionToolsDispatchVersion             = 3
	SessionToolsBrowserVersion              = 4
	SessionToolsAuthorizeToolName           = "runner_session_authorize__v1"
	SessionToolsAuthorizationServerName     = "skymythos-session-authorization"
	SessionToolsServerName                  = "skymythos-session"
	SessionToolSkillRead                    = "system_skill_read__v1"
	SessionToolPresentUI                    = "skymythos_ui_present__v1"
	SessionToolAskUser                      = "skymythos_ask_user__v1"
	SessionToolBrowser                      = "skymythos_browser_use__v1"
	SessionToolProjectMemoryRecall          = "project_memory_recall__v1"
	SessionToolProjectMemoryRemember        = "project_memory_remember__v1"
	SessionToolProjectThreadGet             = "project_thread_get__v1"
	SessionToolProjectThreadDeliveryGet     = "project_thread_delivery_get__v1"
	SessionToolProjectThreadDeliveryCapture = "project_thread_delivery_capture__v1"
	SessionToolProjectThreadReview          = "project_thread_review__v1"
	SessionToolProjectThreadDispatch        = "project_thread_dispatch__v1"
	SessionToolProjectThreadDispatchGet     = "project_thread_dispatch_get__v1"
	SessionToolProjectThreadDispatchStop    = "project_thread_dispatch_stop__v1"
	SessionDispatchPrepareToolName          = "runner_project_dispatch_prepare__v1"
)

// SessionTools 是平台为当前 Turn 签发的本地工具许可，不接受原生模型自行声明。
// 例如允许 skymythos_ui_present__v1 后，Runner 就地校验与记录结果；Authorization
// 仅复核平台身份、作用域与交互屏障，不承担本地状态读取或工具执行。
type SessionTools struct {
	Version       int                       `json:"version"`
	Tools         []string                  `json:"tools"`
	Authorization MCPServer                 `json:"authorization"`
	Dispatch      *ProjectDispatchAuthority `json:"dispatch,omitempty"`
}

// ProjectDispatchAuthority 是平台签发的整个主会话派发归属，不包含执行权限凭据。
type ProjectDispatchAuthority struct {
	OrganizationID       string `json:"organizationId"`
	UserID               string `json:"userId"`
	WorkspaceID          string `json:"workspaceId"`
	ProjectID            string `json:"projectId"`
	ParentConversationID string `json:"parentConversationId"`
	Epoch                uint64 `json:"epoch"`
	MachineID            string `json:"machineId,omitempty"`
}

// SessionToolAuthorization 绑定本地工具与同一 Turn 的交互屏障。
// 普通读取只传 ToolName；提问按同一 InteractionID acquire/check/release，
// 让尚未提交 pending 问题的等待也能阻止另一端开始平台工具。
type SessionToolAuthorization struct {
	ToolName      string `json:"toolName"`
	InteractionID string `json:"interactionId,omitempty"`
	Phase         string `json:"phase,omitempty"`
}

// ValidSessionTools 校验平台签发的白名单与私有授权端点，不校验可变的平台权限。
// 空许可、重复工具或混入 stdio 命令都返回 false，调用方不得降级为任意工具执行。
func ValidSessionTools(value *SessionTools) bool {
	if value == nil || len(value.Tools) == 0 || !validSessionToolCount(value.Version, len(value.Tools)) {
		return false
	}
	seen := make(map[string]bool, len(value.Tools))
	dispatch := false
	for _, name := range value.Tools {
		if !validSessionToolName(value.Version, name) || seen[name] {
			return false
		}
		seen[name] = true
		dispatch = dispatch || IsDispatchSessionTool(name)
	}
	if !validDispatchGrant(value, dispatch) {
		return false
	}
	return validSessionToolsAuthorization(value.Authorization)
}

func validSessionToolCount(version, count int) bool {
	switch version {
	case SessionToolsVersion:
		return count <= 3
	case SessionToolsProjectVersion:
		return count <= 9
	case SessionToolsDispatchVersion:
		return count <= 12
	case SessionToolsBrowserVersion:
		return count <= 13
	default:
		return false
	}
}

func validSessionToolName(version int, name string) bool {
	switch name {
	case SessionToolSkillRead, SessionToolPresentUI, SessionToolAskUser:
		return true
	case SessionToolBrowser:
		return version == SessionToolsBrowserVersion
	default:
		return (version >= SessionToolsProjectVersion && version <= SessionToolsBrowserVersion) && IsProjectSessionTool(name) || (version == SessionToolsDispatchVersion || version == SessionToolsBrowserVersion) && IsDispatchSessionTool(name)
	}
}

// IsDispatchSessionTool 限定本地派发只提供登记、查询和停止，不提供批准。
func IsDispatchSessionTool(name string) bool {
	return name == SessionToolProjectThreadDispatch || name == SessionToolProjectThreadDispatchGet || name == SessionToolProjectThreadDispatchStop
}

func validDispatchGrant(value *SessionTools, containsDispatch bool) bool {
	if value.Dispatch == nil {
		return !containsDispatch
	}
	if (value.Version != SessionToolsDispatchVersion && value.Version != SessionToolsBrowserVersion) || !containsDispatch {
		return false
	}
	scope := value.Dispatch
	if scope.Epoch == 0 {
		return false
	}
	for _, id := range []string{scope.OrganizationID, scope.UserID, scope.WorkspaceID, scope.ProjectID, scope.ParentConversationID} {
		if !validDispatchScopeID(id) {
			return false
		}
	}
	return scope.MachineID == "" || len(scope.MachineID) <= 200 && !strings.ContainsAny(scope.MachineID, "\x00\r\n/\\")
}

func validDispatchScopeID(id string) bool {
	return id != "" && len(id) <= 200 && strings.TrimSpace(id) == id && !strings.ContainsAny(id, "\x00\r\n/\\")
}

// IsProjectSessionTool 报告工具是否属于 v2 项目能力的固定集合。
func IsProjectSessionTool(name string) bool {
	switch name {
	case SessionToolProjectMemoryRecall, SessionToolProjectMemoryRemember, SessionToolProjectThreadGet,
		SessionToolProjectThreadDeliveryGet, SessionToolProjectThreadDeliveryCapture, SessionToolProjectThreadReview:
		return true
	default:
		return false
	}
}

func validSessionToolsAuthorization(server MCPServer) bool {
	if !validSessionAuthorizationShape(server) || !validSessionAuthorizationURL(server.URL) {
		return false
	}
	return validSessionAuthorizationHeaders(server.Headers)
}

func validSessionAuthorizationShape(server MCPServer) bool {
	return server.Name == SessionToolsAuthorizationServerName && (server.Type == "" || server.Type == "http") &&
		server.Command == "" && len(server.Args) == 0 && len(server.Env) == 0 && server.CapabilityID == ""
}

func validSessionAuthorizationURL(raw string) bool {
	endpoint, err := url.Parse(raw)
	return err == nil && endpoint.Host != "" && (endpoint.Scheme == "http" || endpoint.Scheme == "https") &&
		endpoint.User == nil && endpoint.RawQuery == "" && endpoint.Fragment == ""
}

func validSessionAuthorizationHeaders(headers []HTTPHeader) bool {
	if len(headers) == 0 {
		return false
	}
	seen, bearer := map[string]bool{}, false
	for _, header := range headers {
		name := strings.ToLower(header.Name)
		if name == "" || seen[name] || strings.ContainsAny(header.Name+header.Value, "\r\n") {
			return false
		}
		seen[name] = true
		if name == "authorization" {
			bearer = strings.HasPrefix(header.Value, "Bearer ") && len(header.Value) > len("Bearer ")
		}
	}
	return bearer
}
