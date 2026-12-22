// Package agentruntime 承载 Chat 与 Planner 共用的模型-工具循环合同。
// 调用方先完成业务授权并提供工具；Runtime 不读取会话、规划或资产数据库。
package agentruntime

import (
	"context"
	"encoding/json"
	"time"

	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
)

// Runtime 消费已授权的模型和工具快照，返回本次调用结果及实际用量。
// 例如普通 Chat 与 Planner 分别提供自己的工具，均可使用 Eino 或远程实现；
// 框架类型与产品持久状态不穿过此接口，调用取消沿 context 传播。
type Runtime interface {
	Run(context.Context, RuntimeRequest) (RuntimeResult, error)
}

// RuntimeRequest 保存一次模型-工具循环的受信输入；业务侧将授权工具转换成
// AdditionalTools 或远程定义/执行器，不能直接传入 Chat 的提案和记忆服务。
// APIKey 只用于模型调用，Runtime 的结果和错误不得携带它。
type RuntimeRequest struct {
	Protocol modelconfig.ModelProtocol
	BaseURL  string
	APIKey   string
	// MaxOutputTokens is the frozen model output capacity, not a platform budget.
	// Zero means unknown. Only protocols requiring an explicit value use it.
	MaxOutputTokens int
	// OutputTokenLimit 限制此次生成的输出 token；零表示沿用原有模型容量行为。
	OutputTokenLimit int
	Model            string
	ProviderID       string
	Pricing          llmcost.Snapshot
	TurnID           string
	WorkspaceID      string
	SystemPrompt     string
	// TrustedContext is a model-safe JSON projection assembled by the Control
	// Plane from the current Principal and immutable Conversation binding. It is
	// context for model reasoning only; authorization never trusts model output.
	TrustedContext  string
	UserMessage     string
	History         []RuntimeMessage
	PersonalContext string
	// StructuredOutput constrains the provider's terminal assistant text. The
	// runtime must pass this schema to the model boundary; callers still decode
	// and validate the returned JSON under their own domain rules.
	StructuredOutput *StructuredOutput
	AdditionalTools  []RuntimeTool
	// PlannerToolPolicy 仅由可信 Planning 服务注入；nil 保持普通 Agent
	// 对工具参数错误直接终止的既有行为。
	PlannerToolPolicy *PlannerToolPolicy
	// ToolDefinitions and ToolExecutor are the transport-safe form used by a
	// remote Agent Bot. They are mutually exclusive with the in-process tool
	// projections above; both forms resolve to the same RuntimeTool interface.
	ToolDefinitions           []RuntimeToolDefinition
	ToolExecutor              RuntimeToolExecutor
	Budget                    RuntimeBudget
	Observer                  RuntimeObserver
	CaptureObservationContent bool
	// OnTextDelta receives sanitized visible assistant text increments. It never
	// receives reasoning or tool content; nil preserves the non-streaming path.
	OnTextDelta func(context.Context, string) error
}

// PlannerToolDiagnostic 记录服务端分类的无写入工具参数问题，不包含参数正文。
// 已授权 Planner 工具的非法 JSON 产生 ruleId=tool_arguments.invalid_json、
// fieldPath="$"；未授权工具仍终止，不能进入纠错回合。
type PlannerToolDiagnostic struct {
	ToolName      string `json:"toolName"`
	CallID        string `json:"callId"`
	RuleID        string `json:"ruleId"`
	FieldPath     string `json:"fieldPath"`
	Reason        string `json:"reason,omitempty"`
	ArgumentBytes int    `json:"argumentBytes,omitempty"`
}

// PlannerToolPolicy 为一次可信 Planner 请求启用纠错。ToolNames 必须对应已注册
// 工具；策略通过 Agent Bot RPC 传输。Control Plane 的 finalize 工具仅在持久
// receipt 可读取后返回 committed。Runtime 只接受该工具独立调用的终态输出，
// 模型正文与其他工具的同名字段均不能结束生成。
type PlannerToolPolicy struct {
	ToolNames        []string
	FinalizeToolName string
}

type RuntimeCallKind string
type RuntimeCallPhase string

const (
	RuntimeCallModel     RuntimeCallKind  = "model"
	RuntimeCallTool      RuntimeCallKind  = "tool"
	RuntimeCallStarted   RuntimeCallPhase = "started"
	RuntimeCallCompleted RuntimeCallPhase = "completed"
	RuntimeCallFailed    RuntimeCallPhase = "failed"
)

// RuntimeCallObservation is a bounded per-call event. Usage is the current
// model call's delta, never the enclosing RuntimeResult aggregate. Content is
// populated only under the explicit content-capture switch and must be sent to
// the governed content sink, never span attributes.
type RuntimeCallObservation struct {
	Kind                      RuntimeCallKind
	Phase                     RuntimeCallPhase
	CallID, ToolName          string
	Protocol                  modelconfig.ModelProtocol
	ProviderID, ModelID       string
	StartedAt, EndedAt        time.Time
	Usage                     Usage
	Err                       error
	Content                   *RuntimeCallContent
	ReasoningIncludedInOutput bool
}

type RuntimeCallContent struct{ Input, Output []RuntimeContentItem }
type RuntimeContentItem struct{ Role, Source, MessageID, ContentType, Body string }

type RuntimeObserver interface {
	ObserveRuntimeCall(context.Context, RuntimeCallObservation)
}
type RuntimeObserverFunc func(context.Context, RuntimeCallObservation)

func (observe RuntimeObserverFunc) ObserveRuntimeCall(ctx context.Context, call RuntimeCallObservation) {
	if observe != nil {
		observe(ctx, call)
	}
}

// RuntimeMessage is a provider-neutral, already-authorized conversation item.
// It deliberately carries no durable IDs or authorization metadata.
type RuntimeMessage struct {
	Role string `json:"role"`
	Text string `json:"text"`
}

type StructuredOutput struct {
	Name        string
	Description string
	Schema      json.RawMessage
	Strict      bool
}

// RuntimeBudget is a platform policy projection. Runtime adapters must enforce
// positive limits across the complete query-only model/tool loop. Timeout zero
// means no runtime-wide deadline; the parent Context can still cancel the run,
// and each authorized tool retains its independent timeout. A negative timeout
// is invalid. Zero call limits mean unlimited calls.
type RuntimeBudget struct {
	Timeout       time.Duration
	MaxModelCalls int
	MaxToolCalls  int
}

type RuntimeResult struct {
	Presentation    RuntimePresentation
	Text            string
	Usage           Usage
	LastInputTokens int
}

// Usage records provider-visible token accounting. Provider-returned reasoning
// is carried separately in RuntimePresentation; opaque reasoning stays private.
type Usage struct {
	InputTokens      int `json:"inputTokens"`
	OutputTokens     int `json:"outputTokens"`
	TotalTokens      int `json:"totalTokens"`
	ModelCalls       int `json:"modelCalls"`
	ToolCalls        int `json:"toolCalls"`
	ReasoningTokens  int `json:"reasoningTokens,omitempty"`
	CacheReadTokens  int `json:"cacheReadTokens,omitempty"`
	CacheWriteTokens int `json:"cacheWriteTokens,omitempty"`
}
