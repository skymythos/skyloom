package application

import (
	"context"
	"encoding/json"
	"time"

	botchannel "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

func (backend *larkPlatformBackend) processAssistantConfirmation(_ context.Context, principal iam.Principal, session botchannel.Session, input botchannel.ControlInput) (botchannel.Result, error) {
	turn := session.AssistantTurn.Clone()
	if err := validAssistantConfirmation(session, turn, input); err != nil {
		return botchannel.Result{}, err
	}
	if platformPrincipalFingerprint(principal) != turn.Fingerprint {
		return botchannel.Result{}, botchannel.ErrUnauthorized
	}
	turn.Version++
	session.AssistantTurn = turn
	if input.Action == "assistant_cancel" {
		turn.State, turn.Text = "cancelled", "已取消，本次操作未执行。"
		return assistantTurnResult(session), nil
	}
	if input.Action != "assistant_confirm" {
		return botchannel.Result{}, imgateway.ErrInvalid
	}
	turn.State, turn.Text = "executing", "已确认，正在执行。"
	result := assistantTurnResult(session)
	result.Operation = &botchannel.Execution{Kind: botchannel.AssistantConfirmationOperation, ID: turn.ID, StartedAt: time.Now().UTC()}
	return result, nil
}

func validAssistantConfirmation(session botchannel.Session, turn *botchannel.AssistantTurn, input botchannel.ControlInput) error {
	if !assistantConfirmationPresent(turn, input) {
		return imgateway.ErrConflict
	}
	view := input.Card.Assistant
	if !assistantConfirmationState(session, turn, view) {
		return imgateway.ErrConflict
	}
	if view.TurnID != turn.ID || view.Version != turn.Version || input.ExpectedRevision != turn.Version || input.Value != turn.Pending.ID {
		return imgateway.ErrConflict
	}
	if !time.Now().UTC().Before(turn.Pending.ExpiresAt) {
		return imgateway.ErrConflict
	}
	return nil
}

func assistantConfirmationPresent(turn *botchannel.AssistantTurn, input botchannel.ControlInput) bool {
	return turn != nil && turn.Pending != nil && input.Card != nil && input.Card.Assistant != nil
}
func assistantExecutionReady(turn *botchannel.AssistantTurn, operation botchannel.Execution) bool {
	return turn != nil && turn.ID == operation.ID && turn.State == "executing"
}

func assistantConfirmationState(session botchannel.Session, turn *botchannel.AssistantTurn, view *imgateway.AssistantTurnView) bool {
	if session.Mode != larkModeAssistant || turn.ContextEpoch != session.ContextEpoch || turn.State != "confirmation_required" {
		return false
	}
	return view.Confirmation != nil && view.State == "confirmation_required" && view.Confirmation.ID == turn.Pending.ID
}

// advanceAssistantConfirmation 仅推进已经持久确认的冻结请求；写回执与报告作业原子提交。
func (backend *larkPlatformBackend) advanceAssistantConfirmation(ctx context.Context, actor botchannel.Actor, session botchannel.Session, operation botchannel.Execution) (botchannel.Result, error) {
	if operation.Kind == botchannel.AssistantReportOperation {
		return backend.AdvanceOperationProgress(ctx, actor, session, operation, botchannel.Input{})
	}
	turn := session.AssistantTurn.Clone()
	if !assistantExecutionReady(turn, operation) {
		return botchannel.Result{Session: session, KeepSession: true}, nil
	}
	session.AssistantTurn = turn
	principal, err := backend.authorize(ctx, actor, session)
	if err != nil {
		return botchannel.Result{}, err
	}
	if turn.ContextEpoch != session.ContextEpoch || platformPrincipalFingerprint(principal) != turn.Fingerprint {
		return backend.abandonAssistantConfirmation(session, operation), nil
	}
	if turn.Pending == nil || !time.Now().UTC().Before(turn.Pending.ExpiresAt) {
		return finishAssistantOperation(session, "cancelled", "确认已过期，本次操作未执行。"), nil
	}
	assistant, ok := backend.Assistant.(*larkPlatformAssistant)
	if !ok {
		return botchannel.Result{}, ErrPlatformAssistantUnavailable
	}
	startedAt := time.Now()
	receipt, err := assistant.executeConfirmed(ctx, actor, turn)
	endedAt := time.Now()
	if err != nil {
		return botchannel.Result{}, err
	}
	observeConfirmedOperation(turn, receipt, startedAt, endedAt)
	return assistantReceiptResult(session, operation, principal, receipt), nil
}

func assistantReceiptResult(session botchannel.Session, operation botchannel.Execution, principal iam.Principal, receipt json.RawMessage) botchannel.Result {
	turn := session.AssistantTurn
	turn.Receipt = receipt
	var result struct {
		Status string `json:"status"`
	}
	_ = json.Unmarshal(receipt, &result)
	if result.Status == "unknown" || result.Status == "" {
		return finishAssistantOperation(session, "unknown", "操作结果尚未确认，请查询当前业务状态；本次请求不会重复执行。")
	}
	turn.Version++
	turn.State, turn.Text = "reporting", "操作已返回，正在读取当前结果。"
	session.History = nil
	clearAssistantThinking(turn)
	// 丢弃写入前读取证明；旧数据发生合法变化不能令续答永久不可投递。
	session.PlatformAuthority = &botchannel.PlatformAuthority{Fingerprint: platformPrincipalFingerprint(principal)}
	response := assistantTurnResult(session)
	response.Operation = &botchannel.Execution{Kind: botchannel.AssistantReportOperation, ID: turn.ID, StartedAt: operation.StartedAt}
	return response
}

func (a *larkPlatformAssistant) executeConfirmed(ctx context.Context, actor botchannel.Actor, turn *botchannel.AssistantTurn) (json.RawMessage, error) {
	var query map[string]any
	if json.Unmarshal(turn.Pending.Query, &query) != nil {
		return nil, ErrPlatformAssistantInvalid
	}
	preparer, ok := a.operations.(assistantOperationPreparer)
	if !ok {
		return nil, ErrPlatformAssistantUnavailable
	}
	current, err := preparer.PrepareAssistantOperation(ctx, actor.UserID, turn.Pending.OperationID, query, turn.Pending.Body)
	if err != nil {
		return nil, err
	}
	if current.ID != turn.Pending.ID || current.ContractDigest != turn.Pending.ContractDigest {
		return nil, imgateway.ErrConflict
	}
	return a.operations.Invoke(ctx, actor.UserID, turn.RequestID, turn.Pending.OperationID, query, turn.Pending.Body)
}

func finishAssistantOperation(session botchannel.Session, state, text string) botchannel.Result {
	session.AssistantTurn = session.AssistantTurn.Clone()
	session.AssistantTurn.Version++
	session.AssistantTurn.State, session.AssistantTurn.Text = state, text
	session.PlatformAuthority = nil
	session.History = nil
	clearAssistantThinking(session.AssistantTurn)
	return assistantTurnResult(session)
}

func (backend *larkPlatformBackend) abandonAssistantConfirmation(session botchannel.Session, operation botchannel.Execution) botchannel.Result {
	if session.AssistantTurn == nil || session.AssistantTurn.ID != operation.ID {
		return botchannel.Result{Session: session, KeepSession: true}
	}
	return finishAssistantOperation(session, "unknown", "当前账号或权限已变化，操作已停止；请在控制台核对实际业务状态。")
}

func (backend *larkPlatformBackend) expireAssistantConfirmation(session botchannel.Session, operation botchannel.Execution) (botchannel.Result, bool) {
	if time.Since(operation.StartedAt) < 3*time.Minute {
		return botchannel.Result{}, false
	}
	return backend.abandonAssistantConfirmation(session, operation), true
}

func clearAssistantThinking(turn *botchannel.AssistantTurn) {
	if turn == nil || turn.Insights == nil {
		return
	}
	insights := *turn.Insights
	insights.ThinkingSummary = ""
	turn.Insights = &insights
}
