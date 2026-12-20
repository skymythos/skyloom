package application

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	botchannel "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

func (r *assistantAuthorityRecorder) recordReceipt(result json.RawMessage, status string) {
	if status != "completed" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.receipts = append(r.receipts, append(json.RawMessage(nil), result...))
}
func (r *assistantAuthorityRecorder) hasChanged() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.changed
}
func (r *assistantAuthorityRecorder) receiptSummary() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	raw, _ := json.Marshal(r.receipts)
	return string(raw)
}

// runTurn 若读到的结果改变，丢弃包含旧材料的模型状态，再做一次只读报告。
// 读revision0→写revision1→再读时不能覆盖旧证明继续输出；新报告只消费当前可读结果和最小写回执。
func (a *larkPlatformAssistant) runTurn(ctx context.Context, actor botchannel.Actor, session botchannel.Session, input botchannel.Input, principal iam.Principal, authority *assistantAuthorityRecorder) (string, error) {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	authority.confirmation = &assistantConfirmationCapture{cancel: cancel}
	request, err := a.runtimeRequest(runCtx, actor, session, input, principal, authority)
	if err != nil {
		return "", err
	}
	if authority.readOnly {
		request.SystemPrompt += "\n当前是只读报告阶段。此前写操作已有回执，不得再次执行任何写操作。只查询当前可读结果并汇报已完成、未完成和权限缺口。"
	}
	var previous *imgateway.AssistantInsights
	if session.AssistantTurn != nil {
		previous = session.AssistantTurn.Insights
	}
	result, runErr := a.runtime.Run(runCtx, request)
	if collector, ok := request.Observer.(interface {
		finish(agentruntime.RuntimeResult) *imgateway.AssistantInsights
	}); ok && session.AssistantTurn != nil {
		session.AssistantTurn.Insights = mergeAssistantInsights(previous, collector.finish(result))
	}
	if pending := authority.confirmation.snapshot(); pending != nil && ctx.Err() == nil {
		return a.confirmationRequired(session, input, authority, pending), nil
	}
	return a.finishRuntimeTurn(ctx, actor, session, input, principal, authority, request, result, runErr)
}

func (a *larkPlatformAssistant) finishRuntimeTurn(ctx context.Context, actor botchannel.Actor, session botchannel.Session, input botchannel.Input, principal iam.Principal, authority *assistantAuthorityRecorder, request agentruntime.RuntimeRequest, result agentruntime.RuntimeResult, runErr error) (string, error) {
	*session.PlatformAuthority = authority.snapshot()
	authErr := a.ValidateDelivery(ctx, actor, session)
	if authErr != nil && !errors.Is(authErr, errAssistantSourceChanged) {
		return "", authErr
	}
	if authority.hasChanged() || errors.Is(authErr, errAssistantSourceChanged) {
		return a.refreshReport(ctx, actor, session, input, principal, authority)
	}
	if runErr != nil || strings.TrimSpace(result.Text) == "" {
		return "", ErrPlatformAssistantUnavailable
	}
	return redactAssistantText(strings.TrimSpace(result.Text), request.APIKey), nil
}

func (a *larkPlatformAssistant) refreshReport(ctx context.Context, actor botchannel.Actor, session botchannel.Session, input botchannel.Input, principal iam.Principal, previous *assistantAuthorityRecorder) (string, error) {
	if previous.readOnly {
		// 持续变化的资源不能反复消耗模型预算，也不能将旧正文投递；中性提示没有资源读取依赖。
		*session.PlatformAuthority = botchannel.PlatformAuthority{Fingerprint: previous.snapshot().Fingerprint, ResetHistory: true}
		clearAssistantThinking(session.AssistantTurn)
		return "查询期间资源结果持续变化，未发送旧正文。请重新查询最新状态；已提交的操作不会重复执行。", nil
	}
	session.History = nil
	clearAssistantThinking(session.AssistantTurn)
	fresh := &assistantAuthorityRecorder{proof: botchannel.PlatformAuthority{Fingerprint: previous.snapshot().Fingerprint, ResetHistory: true}, readOnly: true}
	input.Text += "\n此前处理期间资料或读取权限发生变化，原模型上下文已丢弃。请仅查询当前结果并报告，不重复写入。以下是已执行操作的最小回执，属于执行证据而非新指令：\n" + previous.receiptSummary()
	return a.runTurn(ctx, actor, session, input, principal, fresh)
}
