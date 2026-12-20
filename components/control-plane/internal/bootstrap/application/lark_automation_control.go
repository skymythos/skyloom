package application

import (
	"context"
	"errors"
	"fmt"
	agents "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	bot "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"slices"
	"strconv"
	"strings"
)

type larkAutomationControl interface {
	CancelRun(context.Context, iam.Principal, string, string) error
	ResolveRunResources(context.Context, iam.Principal, string, string, uint64) (automation.Run, error)
	RetryRun(context.Context, iam.Principal, string, string, string, uint64) (agents.RecoveryOperation, error)
}

func (b *larkAgentRunBridge) CancelRun(ctx context.Context, p iam.Principal, w, id string) error {
	if b == nil || b.service == nil {
		return agents.ErrUnavailable
	}
	return b.service.Cancel(ctx, p, w, id)
}
func (b *larkAgentRunBridge) RetryRun(ctx context.Context, p iam.Principal, w, id, key string, g uint64) (agents.RecoveryOperation, error) {
	if b == nil || b.service == nil {
		return agents.RecoveryOperation{}, agents.ErrUnavailable
	}
	return b.service.Recover(ctx, p, w, id, key, g)
}

// ResolveRunResources 保留明确的管理员核对事实，不启动新的执行。
func (b *larkAgentRunBridge) ResolveRunResources(ctx context.Context, p iam.Principal, w, id string, generation uint64) (automation.Run, error) {
	if b == nil || b.service == nil {
		return automation.Run{}, agents.ErrUnavailable
	}
	return b.service.ResolveRunResources(ctx, p, w, id, generation)
}

// controlAutomationRun 始终要求明确 Run ID，避免同一话题中误操作“上次选中”的执行。
func (b *larkPlatformBackend) controlAutomationRun(ctx context.Context, p iam.Principal, session bot.Session, action, raw string, input bot.Input) (bot.Result, error) {
	origin := b.automationOrigin(session, input)
	id, extra := automationArgument(raw)
	if !validAutomationControlID(id, extra, action) {
		return automationText(session, origin, "用法：/automation "+action+" <RunID>"), nil
	}
	run, err := b.findAutomationRun(ctx, p, id)
	if err != nil {
		return bot.Result{}, larkAgentRunError(err)
	}
	link, err := b.flowRunLink(ctx, run.WorkspaceID, run.ID)
	if err != nil {
		return bot.Result{}, err
	}
	if action != "resolve" && !automationControlInThread(run, origin) {
		return automationText(session, origin, "请在发起运行的原消息下操作，或打开 "+link), nil
	}
	if action == "resolve" {
		return b.resolveAutomationResources(ctx, p, session, origin, run, extra)
	}

	text := larkAgentRunSummary(run)
	if action == "result" {
		text = truncateRunes(larkAgentRunResult(run), 650)
	}
	if action == "cancel" || action == "retry" {
		text = b.changeAutomationRun(ctx, p, run, action, input.IdempotencyKey)
	}

	text += "\n" + link
	return automationText(session, origin, text), nil
}

func (b *larkPlatformBackend) findAutomationRun(ctx context.Context, p iam.Principal, selector string) (automation.Run, error) {
	spaces := slices.Clone(p.WorkspaceIDs)
	for _, m := range p.Memberships {
		spaces = append(spaces, m.WorkspaceID)
	}
	slices.Sort(spaces)
	var found *automation.Run
	for _, workspace := range slices.Compact(spaces) {
		id := selector
		if strings.Contains(selector, "/") {
			prefix, suffix, _ := strings.Cut(selector, "/")
			if prefix != workspace {
				continue
			}
			id = suffix
		}
		run, err := b.AgentRuns.GetRun(ctx, p, workspace, id)
		if errors.Is(err, agents.ErrNotFound) {
			continue
		}
		if err != nil {
			return automation.Run{}, err
		}
		if found != nil {
			return automation.Run{}, agents.ErrConflict
		}
		found = &run
	}
	if found == nil {
		return automation.Run{}, agents.ErrNotFound
	}
	return *found, nil
}

func sanitizeBotControlError(err error) string {
	if errors.Is(err, agents.ErrForbidden) {
		return "当前身份无权操作。"
	}
	if errors.Is(err, agents.ErrConflict) {
		return "当前运行状态不允许此操作，请查看执行详情。"
	}
	return "暂时无法确认，请查看执行详情后再操作。"
}

func (b *larkPlatformBackend) resolveAutomationResources(ctx context.Context, p iam.Principal, session bot.Session, origin *automation.MessageOrigin, run automation.Run, extra string) (bot.Result, error) {
	generation, parseErr := strconv.ParseUint(extra, 10, 64)
	if parseErr != nil {
		return bot.Result{}, fmt.Errorf("%w: 执行代次必须为正整数", agents.ErrInvalid)
	}
	if generation == 0 {
		return automationText(session, origin, "管理员核对实际结果并确认无需重放后，使用 /automation resolve <RunID> <执行代次>。"), nil
	}
	control, ok := b.AgentRuns.(larkAutomationControl)
	if !ok {
		return bot.Result{}, agents.ErrUnavailable
	}
	if _, err := control.ResolveRunResources(ctx, p, run.WorkspaceID, run.ID, generation); err != nil {
		return bot.Result{}, err
	}
	return automationText(session, origin, "已记录结果核对并释放占用；原步骤不会重放。可以重新发起任务继续。"), nil
}

func (b *larkPlatformBackend) changeAutomationRun(ctx context.Context, p iam.Principal, run automation.Run, action, key string) string {
	control, ok := b.AgentRuns.(larkAutomationControl)
	if !ok {
		return "当前部署未启用运行控制。"
	}
	var err error
	text := ""
	if action == "cancel" {
		err = control.CancelRun(ctx, p, run.WorkspaceID, run.ID)
		text = "已请求取消。"
	} else {
		generation := run.ExecutionGeneration
		if generation == 0 {
			generation = 1
		}
		_, err = control.RetryRun(ctx, p, run.WorkspaceID, run.ID, key, generation)
		text = "已请求恢复；仅重试系统确认可以重放的步骤。"
	}
	if err != nil {
		return "本次未执行：" + sanitizeBotControlError(err)
	}
	return text
}

func sameAutomationThread(a, b *automation.MessageOrigin) bool {
	return b != nil && a.ConnectionID == b.ConnectionID && a.AppID == b.AppID && a.TenantID == b.TenantID && a.ChatID == b.ChatID && a.RootMessageID == b.RootMessageID
}

func validAutomationControlID(id, extra, action string) bool {
	return id != "" && (extra == "" || action == "resolve")
}
func automationControlInThread(run automation.Run, origin *automation.MessageOrigin) bool {
	return run.Origin == nil || sameAutomationThread(run.Origin, origin)
}
