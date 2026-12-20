package application

import (
	"context"

	agents "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	bot "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

const automationRunOperation = "automation-run"

func (b *larkPlatformBackend) prepareAutomationRun(ctx context.Context, p iam.Principal, session bot.Session, workspace, id string, revision uint64, request string, input bot.Input) (bot.Result, error) {
	origin := b.automationOrigin(session, input)
	if origin == nil || input.PlatformBotID == "" {
		return bot.Result{}, agents.ErrInvalid
	}
	discussion, _, err := b.automationDiscussion(ctx, p, workspace, origin)
	if err != nil {
		return bot.Result{}, err
	}
	result := reply(session, "")
	result.Acknowledge = true
	result.Operation = &bot.Execution{Kind: automationRunOperation, ID: input.IdempotencyKey, WorkspaceID: workspace, Name: id, StartedAt: b.Now(),
		AutomationRun: &bot.AutomationRunRequest{ConnectorID: input.PlatformBotID, Revision: revision, Inputs: automationDiscussionInputs(request, discussion), Origin: origin}}
	return result, nil
}

func (b *larkPlatformBackend) advanceAutomationRun(ctx context.Context, actor bot.Actor, session bot.Session, op bot.Execution) (bot.Result, error) {
	p, err := b.authorize(ctx, actor, session)
	if err != nil {
		return bot.Result{}, err
	}
	if op.AutomationRun == nil || op.AutomationRun.Origin == nil || op.AutomationRun.ConnectorID == "" || !p.CanAccessWorkspace(op.WorkspaceID) {
		return bot.Result{}, bot.ErrUnauthorized
	}
	request := op.AutomationRun
	active, sourceErr := b.CanDeliverAutomation(ctx, request.ConnectorID)
	if sourceErr != nil {
		return bot.Result{}, sourceErr
	}
	if !active {
		return bot.Result{}, bot.ErrUnauthorized
	}
	run, err := b.invokeFrozenAutomation(ctx, p, op)
	if err != nil {
		return b.automationFailure(session, err)
	}
	return b.acceptAutomationRun(ctx, session, request.Origin, run)
}

func (b *larkPlatformBackend) invokeFrozenAutomation(ctx context.Context, p iam.Principal, op bot.Execution) (automation.Run, error) {
	runs, ok := b.AgentRuns.(larkAutomationRuns)
	if !ok {
		return automation.Run{}, agents.ErrUnavailable
	}
	request := op.AutomationRun
	return runs.InvokeFromMessage(ctx, p, op.WorkspaceID, op.Name, request.Revision, request.Inputs, op.ID, request.Origin)
}
