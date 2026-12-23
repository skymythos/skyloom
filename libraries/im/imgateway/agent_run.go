package imgateway

import "strings"

// AgentRunView 是一次 Fusion Agents 运行的已授权展示投影，不含节点提示词、日志或环境值。
// Version 随运行更新单调增长，只用于覆盖旧快照；Digest 是投影所依据的运行状态摘要，
// 渠道据此判断卡片是否需要刷新。Terminal 的卡片不再自动刷新。
type AgentRunView struct {
	Version     uint64               `json:"version"`
	RunID       string               `json:"runId"`
	WorkspaceID string               `json:"workspaceId"`
	Digest      string               `json:"digest"`
	Terminal    bool                 `json:"terminal,omitempty"`
	Flow        string               `json:"flow"`
	Revision    uint64               `json:"revision"`
	Status      string               `json:"status"`
	StatusText  string               `json:"statusText"`
	Trial       bool                 `json:"trial,omitempty"`
	CreatedAt   string               `json:"createdAt,omitempty"`
	Nodes       []AgentRunNodeView   `json:"nodes,omitempty"`
	Waits       []AgentRunWaitView   `json:"waits,omitempty"`
	Outputs     []AgentRunOutputView `json:"outputs,omitempty"`
	Failure     string               `json:"failure,omitempty"`
	Notice      string               `json:"notice,omitempty"`
}

// AgentRunNodeView 是一个节点的状态。
type AgentRunNodeView struct {
	ID         string `json:"id"`
	Status     string `json:"status"`
	StatusText string `json:"statusText"`
	Duration   string `json:"duration,omitempty"`
}

// AgentRunWaitView 是一个等待审批的节点。CanDecide 表示查看者是审批人或工作区管理者；
// 回调仍由领域服务按当前身份重新核验。
type AgentRunWaitView struct {
	ID        string `json:"id"`
	NodeID    string `json:"nodeId"`
	CanDecide bool   `json:"canDecide"`
}

// AgentRunOutputView 是一个成功节点的结构化输出预览。
type AgentRunOutputView struct {
	NodeID string `json:"nodeId"`
	Text   string `json:"text"`
}

// 运行卡回调。refresh 的 Value 是 RunID；approve 和 reject 的 Value 是等待项 ID（<RunID>:<NodeID>）。
const (
	AgentRunRefresh = "agent_run_refresh"
	AgentRunApprove = "agent_run_approve"
	AgentRunReject  = "agent_run_reject"
)

// cardControlValidator 返回自带状态的卡片（Task 草稿卡、运行卡）回调的形状校验；
// 其他回调返回 nil，按会话控制卡的规则校验。
func cardControlValidator(action string) func(string, *ControlAction) bool {
	switch {
	case strings.HasPrefix(action, "task_draft_"):
		return validTaskDraftControl
	case strings.HasPrefix(action, "agent_run_"):
		return validAgentRunControl
	}
	return nil
}

// validAgentRunControl 只校验运行卡回调的形状；运行归属与审批权限由业务重新核对。
func validAgentRunControl(action string, c *ControlAction) bool {
	if !agentRunControlShape(c) {
		return false
	}
	switch action {
	case AgentRunRefresh:
		return !strings.Contains(c.Value, ":")
	case AgentRunApprove, AgentRunReject:
		runID, nodeID, ok := strings.Cut(c.Value, ":")
		return ok && runID != "" && nodeID != ""
	}
	return false
}

// agentRunControlShape 要求只带 Value 与 ViewVersion，其他控制字段都为空。
func agentRunControlShape(c *ControlAction) bool {
	unused := c.Text + c.QuestionID + c.DraftID + c.Field
	counters := c.Revision | c.MemberRevision | c.QuestionRevision
	collections := len(c.Answers) + len(c.Inputs) + len(c.Values)
	return strings.TrimSpace(c.Value) != "" && len(c.Value) <= 400 && c.ViewVersion != 0 && unused == "" && counters == 0 && collections == 0
}
