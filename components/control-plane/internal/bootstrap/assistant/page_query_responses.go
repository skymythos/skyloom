package assistant

import (
	"strings"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
)

func foundAssistantPageResource(request workspaceagent.AssistantPageResourceQueryRequest, title, status, revision, failureCategory, reason string, nextSteps ...string) workspaceagent.AssistantPageResourceDiagnostic {
	if strings.TrimSpace(title) == "" {
		title = request.ID
	}
	return workspaceagent.AssistantPageResourceDiagnostic{Outcome: "found", Kind: request.Kind, ID: request.ID, Title: title, Status: status, Revision: revision, FailureCategory: failureCategory, Reason: reason, NextSteps: trimAssistantPageNextSteps(nextSteps)}
}

func notFoundAssistantPageResource(request workspaceagent.AssistantPageResourceQueryRequest) workspaceagent.AssistantPageResourceDiagnostic {
	return workspaceagent.AssistantPageResourceDiagnostic{Outcome: "not_found", Kind: request.Kind, ID: request.ID, Title: request.ID, Status: "not_found", FailureCategory: "not_found", Reason: "当前 Workspace 与身份下未找到该资源。", NextSteps: []string{"刷新页面确认资源仍存在。", "检查链接是否属于当前 Workspace。"}}
}

func forbiddenAssistantPageResource(request workspaceagent.AssistantPageResourceQueryRequest) workspaceagent.AssistantPageResourceDiagnostic {
	return workspaceagent.AssistantPageResourceDiagnostic{Outcome: "forbidden", Kind: request.Kind, ID: request.ID, Title: request.ID, Status: "forbidden", FailureCategory: "permission_denied", Reason: "当前身份无权读取该资源，或资源不属于当前 Workspace。", NextSteps: []string{"确认当前 Workspace 与登录身份。", "向资源管理员申请所需读取权限。"}}
}

func unavailableAssistantPageResource(request workspaceagent.AssistantPageResourceQueryRequest) workspaceagent.AssistantPageResourceDiagnostic {
	return workspaceagent.AssistantPageResourceDiagnostic{Outcome: "unavailable", Kind: request.Kind, ID: request.ID, Title: request.ID, Status: "unavailable", FailureCategory: "dependency_unavailable", Reason: "资源诊断依赖当前不可用，未返回缓存或推测状态。", NextSteps: []string{"稍后重试。", "持续失败时检查对应领域服务健康状态。"}}
}

func unsupportedAssistantPageResource(request workspaceagent.AssistantPageResourceQueryRequest) workspaceagent.AssistantPageResourceDiagnostic {
	return workspaceagent.AssistantPageResourceDiagnostic{Outcome: "unsupported", Kind: request.Kind, ID: request.ID, Title: request.ID, Status: "unsupported", FailureCategory: "capability_unavailable", Reason: "当前只读诊断工具尚不支持该资源类型。", NextSteps: []string{"参考当前页面帮助与导航指引。", "不要据此推测资源实时状态。"}}
}

func trimAssistantPageNextSteps(values []string) []string {
	result := make([]string, 0, min(len(values), 3))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		result = append(result, value)
		if len(result) == 3 {
			break
		}
	}
	return result
}
