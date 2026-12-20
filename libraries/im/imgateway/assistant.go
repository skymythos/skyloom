package imgateway

import llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"

// AssistantTurnView 是同一条助手回答的单调投影；确认内容仅供展示，执行参数保存在服务端。
// Version 每次状态变化递增，按钮只能确认其引用的提案和版本。
type AssistantTurnView struct {
	TurnID       string                     `json:"turnId"`
	Version      uint64                     `json:"version"`
	State        string                     `json:"state"`
	Confirmation *AssistantConfirmationView `json:"confirmation,omitempty"`
	Insights     *AssistantInsights         `json:"insights,omitempty"`
}

// AssistantConfirmationView 不携带执行参数或身份；回调只能引用持久提案 ID。
type AssistantConfirmationView struct {
	ID          string `json:"id"`
	OperationID string `json:"operationId"`
	Summary     string `json:"summary"`
}

// AssistantInsights 只包含实际观测值；nil 数值表示未上报，与真实的零不同。
// ThinkingSummary 只能接收供应商可公开的摘要，不得写入隐藏推理或工具原始内容。
type AssistantInsights struct {
	Model           string                  `json:"model,omitempty"`
	ThinkingSummary string                  `json:"thinkingSummary,omitempty"`
	Activities      []AssistantActivityView `json:"activities,omitempty"`
	ElapsedMillis   *int64                  `json:"elapsedMillis,omitempty"`
	ModelMillis     *int64                  `json:"modelMillis,omitempty"`
	ToolMillis      *int64                  `json:"toolMillis,omitempty"`
	ModelCalls      int                     `json:"modelCalls,omitempty"`
	Tokens          *AssistantTokenUsage    `json:"tokens,omitempty"`
	Context         *AssistantContextUsage  `json:"context,omitempty"`
	Cost            *llmcost.Breakdown      `json:"cost,omitempty"`
}

// AssistantActivityView 的名称和种类来自实际工具事件或已加载 Skill，不由模型猜测。
type AssistantActivityView struct {
	ID            string `json:"id"`
	Kind          string `json:"kind"`
	Name          string `json:"name"`
	State         string `json:"state"`
	ElapsedMillis *int64 `json:"elapsedMillis,omitempty"`
}

// AssistantTokenUsage 使用平台归一化口径：缓存包含于输入，推理包含于输出。
// 运行时无法区分缺失与零的字段仅在有正值证据时提供。
type AssistantTokenUsage struct {
	Input      *int64 `json:"input,omitempty"`
	Output     *int64 `json:"output,omitempty"`
	Reasoning  *int64 `json:"reasoning,omitempty"`
	CacheRead  *int64 `json:"cacheRead,omitempty"`
	CacheWrite *int64 `json:"cacheWrite,omitempty"`
}

// AssistantContextUsage 是最后一次模型请求的上下文快照，不是整轮累计输入。
// 未获得分类来源时 Breakdown 留空，不能按比例拆分供应商报告的总数。
type AssistantContextUsage struct {
	UsedTokens     *int64                   `json:"usedTokens,omitempty"`
	CapacityTokens *int64                   `json:"capacityTokens,omitempty"`
	Estimated      bool                     `json:"estimated"`
	Breakdown      []AssistantContextBucket `json:"breakdown,omitempty"`
}

type AssistantContextBucket struct {
	Name   string `json:"name"`
	Tokens int64  `json:"tokens"`
}
