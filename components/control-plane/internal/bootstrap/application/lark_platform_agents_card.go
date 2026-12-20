package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

// 运行卡：一次运行对应一张卡片，状态变化时原位刷新。
const (
	// larkAgentRunOutputLimit 是卡片上单个节点输出预览的字符上限；完整结果用 /result 或 Console 查看。
	larkAgentRunOutputLimit = 1500
	// larkAgentRunRefreshTimeout 是一次刷新任务在依赖故障时的最长重试时间；之后放弃，由下一次状态变化重新登记。
	larkAgentRunRefreshTimeout = 30 * time.Minute
)

// larkAgentRunDigest 是运行状态摘要：状态、执行代次和每个节点的状态。摘要变化时运行卡需要刷新。
func larkAgentRunDigest(run automation.Run) string {
	var builder strings.Builder
	fmt.Fprintf(&builder, "%s\x00%d\x00%d", run.Status, run.ExecutionGeneration, len(run.Nodes))
	for _, node := range run.Nodes {
		builder.WriteString("\x00" + node.ID + "=" + node.Status)
	}
	sum := sha256.Sum256([]byte(builder.String()))
	return hex.EncodeToString(sum[:12])
}

// agentRunView 不再投影审批项，旧 waiting 状态仅显示恢复进度。
func (backend *larkPlatformBackend) agentRunView(_ context.Context, _ iam.Principal, run automation.Run, notice string) (imgateway.AgentRunView, error) {
	return larkAgentRunView(run, notice), nil
}

func larkAgentRunView(run automation.Run, notice string) imgateway.AgentRunView {
	view := imgateway.AgentRunView{
		Version: larkAgentRunVersion(run), RunID: run.ID, WorkspaceID: run.WorkspaceID,
		Digest: larkAgentRunDigest(run), Terminal: terminalAgentRunStatus(run.Status), Flow: larkAgentRunName(run), Revision: run.Revision,
		Status: run.Status, StatusText: larkAgentRunStatus(run.Status), Trial: run.Trial, CreatedAt: larkDisplayTime(run.CreatedAt, time.Local),
		Failure: truncateRunes(run.Failure, 300), Notice: notice,
	}
	for _, node := range run.Nodes {
		view.Nodes = append(view.Nodes, imgateway.AgentRunNodeView{ID: node.ID, Status: node.Status, StatusText: larkAgentRunStatus(node.Status), Duration: larkNodeDuration(node)})
		if output, ok := larkNodeOutput(node, larkAgentRunOutputLimit); ok {
			view.Outputs = append(view.Outputs, output)
		}
	}
	return view
}

// larkAgentRunVersion 以运行更新时间（毫秒）作为卡片版本；没有更新时间的历史运行取 1。
func larkAgentRunVersion(run automation.Run) uint64 {
	if millis := run.UpdatedAt.UnixMilli(); millis > 1 {
		return uint64(millis)
	}
	return 1
}

func larkNodeDuration(node automation.NodeResult) string {
	if node.StartedAt.IsZero() || node.FinishedAt.IsZero() || node.FinishedAt.Before(node.StartedAt) {
		return ""
	}
	return node.FinishedAt.Sub(node.StartedAt).Round(time.Second).String()
}

func larkNodeOutput(node automation.NodeResult, limit int) (imgateway.AgentRunOutputView, bool) {
	if node.Status != automation.NodeSucceeded || len(node.Output) == 0 {
		return imgateway.AgentRunOutputView{}, false
	}
	text, ok := node.Output["result"].(string)
	if !ok || strings.TrimSpace(text) == "" {
		body, err := json.MarshalIndent(node.Output, "", "  ")
		if err != nil {
			return imgateway.AgentRunOutputView{}, false
		}
		text = string(body)
	}
	return imgateway.AgentRunOutputView{NodeID: node.ID, Text: truncateRunes(text, limit)}, true
}

// cardControlProcessor 返回自带状态的卡片回调的处理函数；其他回调返回 nil，按会话控制卡处理。
func (backend *larkPlatformBackend) cardControlProcessor(action string) func(context.Context, iam.Principal, botchannel.Session, botchannel.ControlInput) (botchannel.Result, error) {
	switch {
	case strings.HasPrefix(action, "task_draft_"):
		return backend.processDraftControl
	case strings.HasPrefix(action, "agent_run_"):
		return backend.processAgentRunControl
	}
	return nil
}

// processAgentRunControl 只刷新卡片，不改写会话或运行状态。
func (backend *larkPlatformBackend) processAgentRunControl(ctx context.Context, principal iam.Principal, session botchannel.Session, input botchannel.ControlInput) (botchannel.Result, error) {
	if input.Card == nil || input.Card.AgentRun == nil || backend.AgentRuns == nil || input.Action != imgateway.AgentRunRefresh {
		return botchannel.Result{}, imgateway.ErrConflict
	}
	card := input.Card.AgentRun
	return backend.agentRunCardResult(ctx, principal, session, card.WorkspaceID, card.RunID, "")
}

// agentRunCardResult 重新读取运行并只返回刷新后的卡片。运行已不存在时不更新卡片。
func (backend *larkPlatformBackend) agentRunCardResult(ctx context.Context, principal iam.Principal, session botchannel.Session, workspace, runID, notice string) (botchannel.Result, error) {
	result := botchannel.Result{Session: session, KeepSession: true}
	run, err := backend.agentRun(ctx, principal, workspace, runID)
	if errors.Is(err, agentsservice.ErrNotFound) {
		return result, nil
	}
	if err != nil {
		return botchannel.Result{}, err
	}
	view, err := backend.agentRunView(ctx, principal, run, notice)
	if err != nil {
		return botchannel.Result{}, err
	}
	result.AgentRuns = []imgateway.AgentRunView{view}
	return result, nil
}

// advanceOtherOperation 推进 Task 创建以外的后台操作。运行卡刷新以卡片所有人的当前身份重新渲染；
// 不认识的操作原样结束。
func (backend *larkPlatformBackend) advanceOtherOperation(ctx context.Context, actor botchannel.Actor, session botchannel.Session, operation botchannel.Execution) (botchannel.Result, error) {
	if operation.Kind != botchannel.AgentRunRefreshOperation {
		return reply(session, ""), nil
	}
	principal, err := backend.authorize(ctx, actor, session)
	if err != nil {
		return botchannel.Result{}, err
	}
	if backend.AgentRuns == nil {
		return botchannel.Result{Session: session, KeepSession: true}, nil
	}
	return backend.agentRunCardResult(ctx, principal, session, operation.WorkspaceID, operation.ID, "")
}

// expireAgentRunRefresh 在刷新任务依赖故障超过期限后放弃本次刷新，卡片保持上一次内容。
func (backend *larkPlatformBackend) expireAgentRunRefresh(session botchannel.Session, operation botchannel.Execution) (botchannel.Result, bool) {
	if backend.Now().Sub(operation.StartedAt) < larkAgentRunRefreshTimeout {
		return botchannel.Result{}, false
	}
	return botchannel.Result{Session: session, KeepSession: true}, true
}
