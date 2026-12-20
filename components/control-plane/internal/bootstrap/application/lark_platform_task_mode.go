package application

import (
	"context"
	"errors"
	"fmt"
	"strings"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

// larkTaskPhase 是飞书 Task 模式的指令适用状态，每次从领域快照实时推导，不单独持久化。
type larkTaskPhase string

const (
	larkTaskCreating        larkTaskPhase = "creating"
	larkTaskCreationFailed  larkTaskPhase = "creation_failed"
	larkTaskRunning         larkTaskPhase = "running"
	larkTaskWaitingAnswer   larkTaskPhase = "waiting_answer"
	larkTaskWaitingApproval larkTaskPhase = "waiting_approval"
	larkTaskStageFailed     larkTaskPhase = "stage_failed"
	larkTaskFinished        larkTaskPhase = "finished"
)

func classifyLarkTask(value taskcontract.Snapshot) larkTaskPhase {
	switch value.Status {
	case taskcontract.TaskCompleted, taskcontract.TaskCanceled:
		return larkTaskFinished
	case taskcontract.TaskCreating:
		if value.Creation != nil && value.Creation.Status == taskcontract.CreationFailed {
			return larkTaskCreationFailed
		}
		return larkTaskCreating
	}
	if value.PendingApproval != nil {
		return larkTaskWaitingApproval
	}
	for _, question := range value.Questions {
		if question.State == uq.StatePending {
			return larkTaskWaitingAnswer
		}
	}
	if _, ok := failedLarkTaskStage(value); ok {
		return larkTaskStageFailed
	}
	if value.Status == taskcontract.TaskFailed {
		return larkTaskFinished
	}
	return larkTaskRunning
}

func failedLarkTaskStage(value taskcontract.Snapshot) (taskcontract.StageSnapshot, bool) {
	for _, stage := range value.WorkNodes {
		if stage.Status == taskcontract.StageFailed {
			return stage, true
		}
	}
	return taskcontract.StageSnapshot{}, false
}

func larkTaskSummary(value taskcontract.Snapshot) string {
	var lines []string
	title := value.TaskID
	if strings.TrimSpace(value.Title) != "" {
		title = value.Title + "（" + value.TaskID + "）"
	}
	switch classifyLarkTask(value) {
	case larkTaskCreating:
		lines = append(lines, "Task "+title+"：创建中。", "可用操作：/status 刷新，/cancel 取消。")
	case larkTaskCreationFailed:
		lines = append(lines, "Task "+title+"：创建失败。")
		if value.Creation.Failure != nil && value.Creation.Failure.Retryable {
			lines = append(lines, "可用操作：/retry 重试创建，/cancel 取消。")
		} else {
			lines = append(lines, "该失败不可重试；可 /cancel 取消后在 Console 重新创建。")
		}
	case larkTaskRunning:
		line := "Task " + title + "：执行中。"
		for _, stage := range value.WorkNodes {
			if stage.Status == taskcontract.StageRunning {
				line = "Task " + title + "：执行中，当前节点 " + emptyAs(stage.Title, stage.ID) + "。"
				break
			}
		}
		lines = append(lines, line, "可用操作：/status 刷新，/result 查看结果，/cancel 取消。")
	case larkTaskWaitingAnswer:
		lines = append(lines, "Task "+title+"：等待回答。")
		for _, question := range value.Questions {
			if question.State == uq.StatePending {
				lines = append(lines, "- "+emptyAs(question.Message, question.ID))
			}
		}
		lines = append(lines, "请在对应问题卡中回答；普通消息不会作为回答提交。")
	case larkTaskWaitingApproval:
		lines = append(lines, "Task "+title+"：等待审批。", "请在原审批卡或 Console 中处理；聊天中的“可以”等文字不会作为审批。")
	case larkTaskStageFailed:
		stage, _ := failedLarkTaskStage(value)
		lines = append(lines, "Task "+title+"：节点 "+emptyAs(stage.Title, stage.ID)+" 失败。", "可用操作：/retry 查看恢复方式，/cancel 取消。")
	case larkTaskFinished:
		lines = append(lines, fmt.Sprintf("Task %s：已结束（%s）。", title, value.Status), "可用操作：/result 查看结果。已结束的 Task 不会重跑，如需再次执行请新建 Task。")
	}
	return strings.Join(lines, "\n")
}

// ownedLarkTask 每次重新读取快照并核对创建人；Session 中的 TaskID 只用于定位。
func (backend *larkPlatformBackend) ownedLarkTask(ctx context.Context, session botchannel.Session, principal iam.Principal) (taskcontract.Snapshot, bool, error) {
	if session.LastExecution == nil || session.LastExecution.Kind != "task" || backend.Tasks == nil {
		return taskcontract.Snapshot{}, false, nil
	}
	if !principal.CanAccessWorkspace(session.LastExecution.WorkspaceID) {
		return taskcontract.Snapshot{}, false, errors.Join(botchannel.ErrUnauthorized, conversation.ErrForbidden)
	}
	value, err := backend.Tasks.Snapshot(ctx, session.LastExecution.WorkspaceID, session.LastExecution.ID)
	if err != nil {
		return taskcontract.Snapshot{}, false, err
	}
	if value.CreatedByUserID != principal.SubjectID {
		return taskcontract.Snapshot{}, false, errors.Join(botchannel.ErrUnauthorized, conversation.ErrForbidden)
	}
	return value, true, nil
}

func (backend *larkPlatformBackend) taskStatus(ctx context.Context, session botchannel.Session, principal iam.Principal) (botchannel.Result, error) {
	value, ok, err := backend.ownedLarkTask(ctx, session, principal)
	if err != nil {
		return botchannel.Result{}, err
	}
	if !ok {
		return reply(session, "当前没有选中的 Task，请使用 /task 选择。"), nil
	}
	return reply(session, larkTaskSummary(value)), nil
}

func (backend *larkPlatformBackend) runTask(ctx context.Context, session botchannel.Session, principal iam.Principal, args []string) (botchannel.Result, error) {
	if result, handled, err := backend.runTaskDraft(ctx, session, principal, args); handled || err != nil {
		return result, err
	}
	value, ok, err := backend.ownedLarkTask(ctx, session, principal)
	if err != nil {
		return botchannel.Result{}, err
	}
	if !ok {
		return reply(session, "当前没有可执行的 Task 草稿，使用 /task new 新建。"), nil
	}
	return reply(session, "Task "+value.TaskID+" 已存在，/run 不会重新执行已有 Task。\n"+larkTaskSummary(value)), nil
}

func (backend *larkPlatformBackend) cancelTask(ctx context.Context, session botchannel.Session, principal iam.Principal) (botchannel.Result, error) {
	value, ok, err := backend.ownedLarkTask(ctx, session, principal)
	if err != nil {
		return botchannel.Result{}, err
	}
	if !ok || backend.TaskControl == nil {
		return reply(session, "当前部署不支持从飞书取消 Task。"), nil
	}
	if classifyLarkTask(value) == larkTaskFinished {
		return reply(session, larkTaskSummary(value)), nil
	}
	if err := backend.TaskControl.CancelTask(ctx, value.WorkspaceID, value.TaskID, principal.SubjectID, "用户从飞书取消"); err != nil {
		return botchannel.Result{}, err
	}
	return reply(session, "已提交 Task 取消请求。"), nil
}

func (backend *larkPlatformBackend) retryTask(ctx context.Context, session botchannel.Session, principal iam.Principal) (botchannel.Result, error) {
	value, ok, err := backend.ownedLarkTask(ctx, session, principal)
	if err != nil {
		return botchannel.Result{}, err
	}
	if !ok {
		return reply(session, "当前部署未启用 Task 重试。"), nil
	}
	switch classifyLarkTask(value) {
	case larkTaskCreationFailed:
		if value.Creation.Failure == nil || !value.Creation.Failure.Retryable {
			return reply(session, larkTaskSummary(value)), nil
		}
		if err := backend.Tasks.RetryCreation(ctx, value.WorkspaceID, value.TaskID); err != nil {
			return botchannel.Result{}, err
		}
		return reply(session, "已重试 Task 创建。"), nil
	case larkTaskStageFailed:
		stage, _ := failedLarkTaskStage(value)
		return reply(session, "节点 "+emptyAs(stage.Title, stage.ID)+" 的恢复需要填写恢复指导并确认可能的副作用；飞书恢复确认卡尚未接入，请在 Console 的 Task 详情中恢复。"), nil
	default:
		return reply(session, "当前状态不能重试。\n"+larkTaskSummary(value)), nil
	}
}

func (backend *larkPlatformBackend) pollTask(ctx context.Context, principal iam.Principal, execution botchannel.Execution) (botchannel.PollResult, error) {
	if !principal.CanAccessWorkspace(execution.WorkspaceID) {
		return botchannel.PollResult{}, conversation.ErrForbidden
	}
	if backend.Tasks == nil {
		return botchannel.PollResult{Done: true, Text: "当前部署未启用 Task 查询。"}, nil
	}
	value, err := backend.Tasks.Snapshot(ctx, execution.WorkspaceID, execution.ID)
	if err != nil {
		return botchannel.PollResult{}, err
	}
	if value.CreatedByUserID != principal.SubjectID {
		return botchannel.PollResult{}, conversation.ErrForbidden
	}
	done := value.Status == taskcontract.TaskCompleted || value.Status == taskcontract.TaskFailed || value.Status == taskcontract.TaskCanceled
	return botchannel.PollResult{Done: done, Text: fmt.Sprintf("Task %s：%s", value.TaskID, value.Status)}, nil
}
