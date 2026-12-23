package conversation

import (
	"context"
	"encoding/json"
	"fmt"
)

func (a *Application) enqueueOriginCompletion(ctx context.Context, c FlowCompletion, text string) (Outbox, error) {
	o := c.Origin
	payload := outboxPayload{OriginAppID: o.AppID, OriginGroup: o.Group, Provider: o.Provider, TenantID: o.TenantID, ConnectionID: o.ConnectionID, ExternalChatID: o.ChatID, ExternalThreadID: o.RootMessageID, OriginMessageID: o.MessageID, ExecutionGeneration: c.ExecutionGeneration, WorkspaceID: c.WorkspaceID, RunID: c.RunID, Text: text, FlowCompletion: c.view}
	if a.flowOriginAuthorizer == nil {
		return Outbox{}, ErrForbidden
	}
	if err := a.flowOriginAuthorizer(ctx, payload); err != nil {
		return Outbox{}, err
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return Outbox{}, err
	}
	key := FlowCompletionDedupeKey(c.Locator, c.RunID) + fmt.Sprintf(":g%d", c.ExecutionGeneration)
	now := a.now().UTC()
	return a.repository.EnqueueOutbox(ctx, Outbox{ID: key, DedupeKey: key, Kind: OutboxKindFlowCompleted, Payload: raw, State: OutboxQueued, AvailableAt: now, CreatedAt: now, UpdatedAt: now})
}
