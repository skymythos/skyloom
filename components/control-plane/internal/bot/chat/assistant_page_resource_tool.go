package workspaceagent

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

const (
	AssistantPageResourceToolName    = "assistant_page_resource"
	AssistantPageResourceToolVersion = "v1"
)

// AssistantPageResourceQueryRequest 定位 Conversation Workspace 内的一个资源。
// WorkspaceID 由平台绑定，模型不能提供或覆盖。
type AssistantPageResourceQueryRequest struct {
	WorkspaceID string `json:"workspaceId"`
	Kind        string `json:"kind"`
	ID          string `json:"id"`
}

// AssistantPageResourceDiagnostic 是刻意收窄且不含秘密的资源视图。
// 实现必须显式投影字段，不能序列化领域对象或透传依赖错误。
type AssistantPageResourceDiagnostic struct {
	Outcome         string                   `json:"outcome"`
	Kind            string                   `json:"kind"`
	ID              string                   `json:"id"`
	Title           string                   `json:"title"`
	Status          string                   `json:"status"`
	Revision        string                   `json:"revision,omitempty"`
	FailureCategory string                   `json:"failureCategory,omitempty"`
	Reason          string                   `json:"reason,omitempty"`
	NextSteps       []string                 `json:"nextSteps"`
	TaskDiagnosis   *AssistantTaskDiagnostic `json:"taskDiagnosis,omitempty"`
	ThreadDiagnosis *api.ThreadDiagnostic    `json:"threadDiagnosis,omitempty"`
}

// AssistantPageResourceQueryService 按领域读取权限查询一个资源，且只返回上述诊断投影。
type AssistantPageResourceQueryService interface {
	QueryAssistantPageResource(context.Context, identity.Principal, AssistantPageResourceQueryRequest) (AssistantPageResourceDiagnostic, error)
}

// NewAssistantPageResourceQueryTool 创建只读且绑定 Workspace 的页面资源诊断工具。
// 运行时先校验模型可见的 kind 和 id，再注入 WorkspaceID；执行器调用领域服务前
// 重新校验已认证身份。
func NewAssistantPageResourceQueryTool(service AssistantPageResourceQueryService) (QueryToolRegistration, error) {
	if service == nil {
		return QueryToolRegistration{}, ErrInvalidQueryTool
	}
	executor := QueryToolExecutorFunc(func(ctx context.Context, call QueryToolCall) (json.RawMessage, error) {
		principal, ok := identity.PrincipalFromContext(ctx)
		if !ok || !principal.CanAccessWorkspace(call.WorkspaceID) {
			return nil, ErrQueryToolAuthorization
		}
		var request AssistantPageResourceQueryRequest
		if json.Unmarshal(call.Arguments, &request) != nil || request.WorkspaceID != call.WorkspaceID {
			return nil, ErrQueryToolAuthorization
		}
		request.Kind, request.ID = strings.TrimSpace(request.Kind), strings.TrimSpace(request.ID)
		if request.Kind == "" || request.ID == "" || len(request.Kind) > 64 || len(request.ID) > 256 {
			return nil, ErrInvalidQueryTool
		}
		result, err := service.QueryAssistantPageResource(ctx, principal, request)
		if err != nil {
			return nil, err
		}
		return json.Marshal(result)
	})
	return QueryToolRegistration{Definition: QueryToolDefinition{
		Name: AssistantPageResourceToolName, Version: AssistantPageResourceToolVersion,
		Description:  "Inspect one resource referenced by the current Console page using the authenticated user's existing domain permissions. For kind=thread, reads the authoritative Runner projection, same-generation failed and recent Turns, delivery gaps and publication registration; a later successful Turn does not erase failures in that generation. For tasks, returns current failed WorkNodes, recent attempts, fixed failure signatures and available telemetry. Use these facts to diagnose failures and distinguish evidence from unknown root causes. Never returns prompts, document content, credentials, environment values, personal paths, or raw logs.",
		InputSchema:  json.RawMessage(`{"type":"object","required":["kind","id"],"properties":{"kind":{"type":"string","minLength":1,"maxLength":64},"id":{"type":"string","minLength":1,"maxLength":256}},"additionalProperties":false}`),
		OutputSchema: json.RawMessage(`{"type":"object","required":["outcome","kind","id","title","status","nextSteps"],"properties":{"outcome":{"type":"string","enum":["found","not_found","forbidden","unavailable","unsupported"]},"kind":{"type":"string"},"id":{"type":"string"},"title":{"type":"string"},"status":{"type":"string"},"revision":{"type":"string"},"failureCategory":{"type":"string"},"reason":{"type":"string","maxLength":240},"nextSteps":{"type":"array","maxItems":3,"items":{"type":"string","maxLength":160}},"taskDiagnosis":` + assistantTaskDiagnosticSchema + `,"threadDiagnosis":` + assistantThreadDiagnosticSchema + `},"additionalProperties":false}`),
		Timeout:      10 * time.Second, MaxOutputBytes: 24 << 10,
	}, Executor: executor}, nil
}
