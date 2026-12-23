package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

// SetPlatformFlowAuthorizer 安装平台 Bot 结果投递的当前身份与冻结目标复核。
func (a *Application) SetPlatformFlowAuthorizer(authorize func(context.Context, outboxPayload) (ChatLocator, error)) {
	a.flowPlatformAuthorizer = authorize
}

func (a *Application) enqueuePlatformCompletion(ctx context.Context, c FlowCompletion, text string) (Outbox, error) {
	if a.flowPlatformAuthorizer == nil {
		return Outbox{}, ErrForbidden
	}
	payload := outboxPayload{PlatformBotID: c.PlatformBotID, ExternalUserID: c.ExternalUserID, WorkspaceID: c.WorkspaceID, RunID: c.RunID, ExecutionGeneration: c.ExecutionGeneration, Text: text, FlowCompletion: c.view}
	locator, err := a.flowPlatformAuthorizer(ctx, payload)
	denied := errors.Is(err, ErrForbidden)
	if err != nil && !denied {
		return Outbox{}, err
	}
	if locator.Provider == "" || locator.TenantID == "" {
		return Outbox{}, ErrForbidden
	}
	payload.Provider, payload.TenantID = locator.Provider, locator.TenantID
	raw, err := json.Marshal(payload)
	if err != nil {
		return Outbox{}, err
	}
	key := FlowCompletionDedupeKey(locator, c.RunID) + fmt.Sprintf(":g%d", c.ExecutionGeneration)
	now := a.now().UTC()
	out := Outbox{ID: key, DedupeKey: key, Kind: OutboxKindFlowCompleted, Payload: raw, State: OutboxQueued, AvailableAt: now, CreatedAt: now, UpdatedAt: now}
	if denied {
		out.State, out.LastError = OutboxDeadLetter, "platform delivery forbidden"
	}
	return a.repository.EnqueueOutbox(ctx, out)
}
