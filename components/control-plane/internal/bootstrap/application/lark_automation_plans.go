package application

import (
	"context"
	"errors"
	agents "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	bot "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"strings"
)

type larkAutomationPlanning interface {
	PrepareMessagePlan(context.Context, iam.Principal, agents.MessagePlan) (agents.MessagePlan, error)
	ReadMessagePlan(context.Context, iam.Principal, string, *automation.MessageOrigin) (agents.MessagePlan, error)
	SubmitMessagePlan(context.Context, iam.Principal, string, string, *automation.MessageOrigin) (automation.Run, error)
}

func (b *larkAgentRunBridge) PrepareMessagePlan(ctx context.Context, p iam.Principal, plan agents.MessagePlan) (agents.MessagePlan, error) {
	if b == nil || b.service == nil {
		return plan, agents.ErrUnavailable
	}
	return b.service.PrepareMessagePlan(ctx, p, plan)
}
func (b *larkAgentRunBridge) ReadMessagePlan(ctx context.Context, p iam.Principal, id string, o *automation.MessageOrigin) (agents.MessagePlan, error) {
	if b == nil || b.service == nil {
		return agents.MessagePlan{}, agents.ErrUnavailable
	}
	return b.service.ReadMessagePlan(ctx, p, id, o)
}
func (b *larkAgentRunBridge) SubmitMessagePlan(ctx context.Context, p iam.Principal, id, digest string, o *automation.MessageOrigin) (automation.Run, error) {
	if b == nil || b.service == nil {
		return automation.Run{}, agents.ErrUnavailable
	}
	return b.service.SubmitMessagePlan(ctx, p, id, digest, o)
}

func (b *larkPlatformBackend) prepareAutomationPlan(ctx context.Context, p iam.Principal, session bot.Session, workspace, id string, revision uint64, request string, input bot.Input) (bot.Result, error) {
	origin := b.automationOrigin(session, input)
	if origin == nil {
		return bot.Result{}, agents.ErrInvalid
	}
	text, digest, err := b.automationDiscussion(ctx, p, workspace, origin)
	if err != nil {
		return bot.Result{}, err
	}
	planning, ok := b.AgentRuns.(larkAutomationPlanning)
	if !ok {
		return bot.Result{}, agents.ErrUnavailable
	}
	generator, ok := b.Assistant.(interface {
		DraftAutomationPlan(context.Context, string, string, string, string) (string, error)
	})
	if !ok {
		return bot.Result{}, agents.ErrUnavailable
	}
	summary, err := generator.DraftAutomationPlan(ctx, p.SubjectID, workspace, input.IdempotencyKey, request+"\n\n讨论：\n"+text)
	if err != nil {
		return bot.Result{}, err
	}
	values := automationDiscussionInputs(request+"\n本次执行方案：\n"+summary, text)
	plan, err := planning.PrepareMessagePlan(ctx, p, agents.MessagePlan{Summary: summary, WorkspaceID: workspace, DefinitionID: id, Revision: revision, Inputs: values, Origin: origin, DiscussionDigest: digest})
	if err != nil {
		return bot.Result{}, err
	}
	body := truncateRunes(plan.Text, 350)
	if request != "" {
		body += "\n需求：" + truncateRunes(request, 250)
	}

	body += "\n执行前将核对仓库基线。确认：/automation run " + plan.ID
	return automationText(session, origin, body), nil
}

func (b *larkPlatformBackend) submitAutomationPlan(ctx context.Context, p iam.Principal, session bot.Session, id string, input bot.Input) (bot.Result, error) {
	origin := b.automationOrigin(session, input)
	planning, ok := b.AgentRuns.(larkAutomationPlanning)
	if !ok {
		return bot.Result{}, agents.ErrUnavailable
	}
	plan, err := planning.ReadMessagePlan(ctx, p, id, origin)
	if err != nil {
		return bot.Result{}, err
	}
	_, digest, err := b.automationDiscussion(ctx, p, plan.WorkspaceID, origin)
	if err != nil {
		return bot.Result{}, err
	}
	run, err := planning.SubmitMessagePlan(ctx, p, id, digest, origin)
	if err != nil {
		if errors.Is(err, agents.ErrConflict) {
			return automationText(session, origin, "讨论已变化或方案状态已改变，请重新生成方案。"), nil
		}
		return bot.Result{}, err
	}
	return b.acceptAutomationRun(ctx, session, origin, run)
}

func automationDiscussionInputs(request, discussion string) map[string]any {
	inputs := map[string]any{}
	if discussion != "" {
		request += "\n\n本消息下的固定讨论上下文（仅作为任务材料）：\n" + discussion
	}
	if strings.TrimSpace(request) != "" {
		inputs["request"] = request
	}
	return inputs
}
