package assistant

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
)

const assistantTaskEvidenceLimit = 3

type assistantTaskObservabilityReader interface {
	Observability(context.Context, string, string) (observability.Report, error)
}

// taskDiagnostic 先读取持久化任务，再按相同 Workspace 读取观测；观测失败不丢失任务证据。
// 只对当前失败节点投影最近三次尝试，任何日志、Prompt 或依赖错误都不进入输出。
func (query *PageResourceQuery) taskDiagnostic(ctx context.Context, value taskcontract.Snapshot) (*workspaceagent.AssistantTaskDiagnostic, error) {
	diagnostic := projectAssistantTaskSnapshot(value)
	if reader, ok := query.Tasks.(assistantTaskObservabilityReader); ok && diagnostic.FailedWorkNodeCount > 0 {
		// 观测是补充证据；给它独立预算，避免耗尽工具超时后连已读取的任务证据也丢失。
		telemetryCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		report, err := reader.Observability(telemetryCtx, value.WorkspaceID, value.TaskID)
		cancel()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err == nil {
			applyAssistantTaskTelemetry(diagnostic, report, value.ExecutionGeneration)
		}
	}
	if diagnostic.TelemetryAvailability != string(observability.AvailabilityAvailable) {
		diagnostic.Limitations = append(diagnostic.Limitations, "观测缺失或不完整；缺失的调用与会话记录不能证明它们没有发生。")
	}
	return diagnostic, nil
}

func projectAssistantTaskSnapshot(value taskcontract.Snapshot) *workspaceagent.AssistantTaskDiagnostic {
	diagnostic := &workspaceagent.AssistantTaskDiagnostic{
		RuntimeAvailable: value.RuntimeAvailable, WorkNodeCount: len(value.WorkNodes),
		TelemetryAvailability: "unavailable", WorkNodes: []workspaceagent.AssistantTaskWorkNode{},
		Limitations: []string{"错误特征用于定位失败阶段，不足以独立证明底层根因；未读取原始日志或对话正文。"},
	}
	if value.Creation != nil && value.Creation.Failure != nil {
		diagnostic.Creation = &workspaceagent.AssistantTaskCreation{
			Status: string(value.Creation.Status), Phase: string(value.Creation.Phase),
			Attempt: value.Creation.Attempt, Retryable: value.Creation.Failure.Retryable,
		}
	}
	for _, node := range value.WorkNodes {
		if node.Status != taskcontract.StageFailed {
			continue
		}
		diagnostic.FailedWorkNodeCount++
		if len(diagnostic.WorkNodes) == assistantTaskEvidenceLimit {
			diagnostic.Truncated = true
			continue
		}
		projected, truncated := assistantTaskWorkNode(node)
		diagnostic.WorkNodes = append(diagnostic.WorkNodes, projected)
		diagnostic.Truncated = diagnostic.Truncated || truncated
	}
	return diagnostic
}

func assistantTaskWorkNode(node taskcontract.StageSnapshot) (workspaceagent.AssistantTaskWorkNode, bool) {
	// 当前快照优先于历史条目，防止同一尝试的旧失败覆盖最终状态。
	attempts := []taskcontract.StageAttemptSnapshot{{Attempt: node.Attempt, Generation: node.Generation, Status: node.Status, Failure: node.Failure}}
	for _, attempt := range node.Attempts {
		if attempt.Attempt != node.Attempt || attempt.Generation != node.Generation {
			attempts = append(attempts, attempt)
		}
	}
	slices.SortFunc(attempts[1:], func(a, b taskcontract.StageAttemptSnapshot) int {
		return cmp.Or(cmp.Compare(b.Generation, a.Generation), cmp.Compare(b.Attempt, a.Attempt))
	})
	result := workspaceagent.AssistantTaskWorkNode{
		ID: assistantTaskLabel(node.ID, 256), Title: assistantTaskLabel(node.Title, 160), Status: string(node.Status),
		Attempt: node.Attempt, Generation: node.Generation, Attempts: []workspaceagent.AssistantTaskAttempt{},
	}
	for _, attempt := range attempts[:min(len(attempts), assistantTaskEvidenceLimit)] {
		projected := workspaceagent.AssistantTaskAttempt{
			Attempt: attempt.Attempt, Generation: attempt.Generation, Status: string(attempt.Status), Superseded: attempt.Superseded,
		}
		if attempt.Status == taskcontract.StageFailed || attempt.Failure != "" {
			projected.Failure = assistantTaskFailure(attempt.Failure)
		}
		result.Attempts = append(result.Attempts, projected)
	}
	return result, len(attempts) > assistantTaskEvidenceLimit
}

func assistantTaskLabel(value string, limit int) string {
	runes := []rune(strings.ToValidUTF8(strings.TrimSpace(value), ""))
	return string(runes[:min(len(runes), limit)])
}

func applyAssistantTaskTelemetry(diagnostic *workspaceagent.AssistantTaskDiagnostic, report observability.Report, generation int) {
	diagnostic.TelemetryAvailability = string(report.Overview.Availability)
	// 观测按 Attempt 聚合但不带节点 Generation。重跑后的同号 Attempt 可能属于旧执行，不能混用。
	if generation > 1 {
		diagnostic.Limitations = append(diagnostic.Limitations, "任务已重跑；观测缺少执行代次标识，未关联可能属于旧执行的尝试指标。")
		return
	}
	for nodeIndex := range diagnostic.WorkNodes {
		node := &diagnostic.WorkNodes[nodeIndex]
		for attemptIndex := range node.Attempts {
			attempt := &node.Attempts[attemptIndex]
			attempt.Telemetry = assistantTaskAttemptTelemetry(report.Overview.WorkNodes, node.ID, attempt.Attempt)
		}
	}
}

func assistantTaskAttemptTelemetry(rollups []observability.StageRollup, nodeID string, attempt int) *workspaceagent.AssistantTaskTelemetry {
	for _, rollup := range rollups {
		if rollup.WorkNodeID == nodeID && rollup.Attempt == attempt {
			return &workspaceagent.AssistantTaskTelemetry{
				DurationMS: rollup.DurationMS, AgentTurns: rollup.AgentTurns, LLMCalls: rollup.LLMCalls,
				ToolCalls: rollup.ToolCalls, ToolErrors: rollup.ToolErrors,
			}
		}
	}
	return nil
}
