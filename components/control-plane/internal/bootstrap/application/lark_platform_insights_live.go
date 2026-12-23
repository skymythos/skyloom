package application

import (
	"context"
	"sync"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	botchannel "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

// assistantObservedProgress 串行化正文和工具事件的展示；原始参数、工具内容与错误不进入卡片。
// 发布失败取消当前模型轮，不能在投递授权或持久化失败后继续执行工具。
type assistantObservedProgress struct {
	mu          sync.Mutex
	collector   *assistantInsightsCollector
	previous    *imgateway.AssistantInsights
	assistant   *larkPlatformAssistant
	actor       botchannel.Actor
	session     botchannel.Session
	input       botchannel.Input
	authority   *assistantAuthorityRecorder
	textDelta   func(context.Context, string) error
	bodyStarted bool
	err         error
}

func (a *larkPlatformAssistant) observeAssistantProgress(actor botchannel.Actor, session botchannel.Session, input botchannel.Input, authority *assistantAuthorityRecorder, model modelconfig.FrozenModel) *assistantObservedProgress {
	live := &assistantObservedProgress{collector: newAssistantInsights(model), assistant: a, actor: actor, session: session, input: input, authority: authority}
	if session.AssistantTurn != nil {
		live.previous = session.AssistantTurn.Insights
	}
	live.textDelta = a.authorizedProgress(actor, session, input, authority, model.APIKey)
	return live
}

func (live *assistantObservedProgress) delta(ctx context.Context, text string) error {
	live.mu.Lock()
	defer live.mu.Unlock()
	if live.err != nil {
		return live.err
	}
	live.updateInsights()
	if live.textDelta != nil {
		live.err = live.textDelta(ctx, text)
		live.bodyStarted = true
	}
	live.stopOnError()
	return live.err
}

func (live *assistantObservedProgress) ObserveRuntimeCall(ctx context.Context, call agentruntime.RuntimeCallObservation) {
	live.mu.Lock()
	defer live.mu.Unlock()
	live.collector.ObserveRuntimeCall(ctx, call)
	if live.err != nil || ctx.Err() != nil || live.session.AssistantTurn == nil || live.input.ProgressSnapshot == nil {
		return
	}
	live.updateInsights()
	live.err = live.publish(ctx)
	live.stopOnError()
}

func (live *assistantObservedProgress) stopOnError() {
	if live.err != nil && live.authority.confirmation != nil && live.authority.confirmation.cancel != nil {
		live.authority.confirmation.cancel()
	}
}

func (live *assistantObservedProgress) updateInsights() {
	if turn := live.session.AssistantTurn; turn != nil {
		turn.Insights = mergeAssistantInsights(live.previous, live.collector.snapshot())
	}
}

func (live *assistantObservedProgress) publish(ctx context.Context) error {
	proof := live.authority.snapshot()
	session := live.session
	session.PlatformAuthority = &proof
	if err := live.assistant.ValidateDelivery(ctx, live.actor, session); err != nil {
		return err
	}
	turn := session.AssistantTurn
	text := turn.Text
	if !live.bodyStarted || text == "" {
		text = "正在处理…"
	}
	turn.Version++
	return live.input.ProgressSnapshot(ctx, text, proof, turn.View())
}

func (live *assistantObservedProgress) finish(result agentruntime.RuntimeResult) *imgateway.AssistantInsights {
	live.mu.Lock()
	defer live.mu.Unlock()
	return live.collector.finish(result)
}
