// Package sandboxdiagnostic 定义通过 A2A 1.0 JSONRPC 执行 Sandbox 诊断的内部合同。
// TLS 与目标解析由调用者负责；本包仍逐请求执行用户及目标授权。
package sandboxdiagnostic

import (
	"context"
	"encoding/json"
)

// UserHeader 由可信控制面设置，不能从模型生成的参数恢复调用者身份。
const UserHeader = "X-Fusion-Diagnostic-User"

// Target 固定一次诊断的资源身份与代次，授权器必须核对当前资源状态。
// Generation 是运行实例代次，ExecutionGeneration 是 Task 执行代次，两者必须独立绑定。
type Target struct {
	Kind                string `json:"kind"`
	ID                  string `json:"id"`
	WorkspaceID         string `json:"workspaceId"`
	OwnerID             string `json:"ownerId,omitempty"`
	Generation          uint64 `json:"generation"`
	ExecutionGeneration int    `json:"executionGeneration,omitempty"`
	WorkNodeID          string `json:"workNodeId,omitempty"`
	Attempt             int    `json:"attempt,omitempty"`
	NodeID              string `json:"nodeId,omitempty"`
	AttemptID           string `json:"attemptId,omitempty"`
}

// Model 是仅在内部受保护链路传输的模型配置，不属于报告合同。
type Model struct {
	Protocol            string `json:"protocol"`
	BaseURL             string `json:"baseUrl"`
	APIKey              string `json:"apiKey"`
	ModelID             string `json:"modelId"`
	ProviderID          string `json:"providerId"`
	ContextWindowTokens int    `json:"contextWindowTokens"`
	MaxOutputTokens     int    `json:"maxOutputTokens"`
}

// Message 是用于续接诊断的纯文本历史。
type Message struct {
	Role string `json:"role"`
	Text string `json:"text"`
}

// Origin 由可信 Worker 绑定学习来源，模型生成的参数不能覆盖这些字段。
type Origin struct {
	ConversationID string `json:"conversationId"`
	TurnID         string `json:"turnId"`
	ProjectID      string `json:"projectId,omitempty"`
	AudienceKind   string `json:"audienceKind"`
	AudienceID     string `json:"audienceId"`
}

// ExecutableScript 是控制面按当前来源权限选择的不可变方法版本。
// SourceDigest 绑定实际 Code 字节；RequiredTools 仅声明依赖，不授予查询权限。
type ExecutableScript struct {
	ID            string          `json:"id"`
	Revision      string          `json:"revision"`
	Description   string          `json:"description"`
	SourceDigest  string          `json:"sourceDigest"`
	Code          string          `json:"code"`
	InputSchema   json.RawMessage `json:"inputSchema"`
	RequiredTools []string        `json:"requiredTools"`
}

// Request 使用 DelegationID 作为幂等键；同键修改任意输入会被拒绝。
type Request struct {
	DelegationID       string             `json:"delegationId"`
	ContextID          string             `json:"contextId"`
	ParentDelegationID string             `json:"parentDelegationId,omitempty"`
	UserID             string             `json:"userId"`
	Question           string             `json:"question"`
	Target             Target             `json:"target"`
	History            []Message          `json:"history,omitempty"`
	Model              *Model             `json:"model,omitempty"`
	Queries            *QueryBridge       `json:"queries,omitempty"`
	Methods            []ExecutableScript `json:"methods,omitempty"`
	Origin             *Origin            `json:"origin,omitempty"`
}

// QueryBridge 由控制面为一次活跃诊断签发；凭据仅供宿主使用，
// 不能进入 Prompt、源码、报告或遥测。
type QueryBridge struct {
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers,omitempty"`
	Tools   map[string]string `json:"tools"`
}

// Evidence 记录可展示的诊断依据；执行器不得向其中写入凭据。
type Evidence struct {
	Source string `json:"source"`
	Text   string `json:"text"`
}

// Report 是可向用户展示的无凭据回执，Status 为 completed、failed 或 canceled。
type Report struct {
	DelegationID string     `json:"delegationId"`
	ContextID    string     `json:"contextId"`
	Status       string     `json:"status"`
	Text         string     `json:"text"`
	Target       Target     `json:"target"`
	Evidence     []Evidence `json:"evidence,omitempty"`
	Limitations  []string   `json:"limitations,omitempty"`
}

// Executor 执行已授权请求，须响应 ctx 取消并保证报告不含凭据。
// 例如 Question="检查工作目录" 成功返回报告；依赖失败返回 error，错误原文不会发送给客户端。
type Executor interface {
	Diagnose(context.Context, Request) (Report, error)
}

// ExecutorFunc 将诊断函数适配为 Executor。
type ExecutorFunc func(context.Context, Request) (Report, error)

// Diagnose 调用底层函数并沿用其取消及错误语义。
func (f ExecutorFunc) Diagnose(ctx context.Context, request Request) (Report, error) {
	return f(ctx, request)
}
