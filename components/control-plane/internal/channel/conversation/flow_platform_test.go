package conversation_test

import (
	"context"
	"encoding/json"
	"errors"
	conversation "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	"testing"
)

func TestPlatformCompletionUsesOutboxWithoutLegacyChatBinding(t *testing.T) {
	app, _, _ := newGroupApplication(t)
	c, ok := conversation.ParseFlowCompletion(flowEventBody("cowork.run.succeeded", `{"runId":"private-run","executionGeneration":1,"conclusion":"done","deliverTo":{"platformBotId":"platform-bot-current","externalUserId":"ou_me"}}`))
	if !ok || c.PlatformBotID != "platform-bot-current" {
		t.Fatal(c, ok)
	}
	relay, err := conversation.NewFlowCompletionRelay(&testFlowCompletionSource{}, app, "https://console.example")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := relay.Relay(t.Context(), c); !errors.Is(err, conversation.ErrForbidden) {
		t.Fatal("unconfigured platform accepted", err)
	}
	app.SetPlatformFlowAuthorizer(func(_ context.Context, p conversation.OutboxPayload) (conversation.ChatLocator, error) {
		if p.ExternalUserID != "ou_me" || p.ExternalChatID != "" || p.PlatformBotID != c.PlatformBotID {
			return conversation.ChatLocator{}, conversation.ErrForbidden
		}
		return conversation.ChatLocator{Provider: "lark", TenantID: "tenant-a"}, nil
	})
	first, err := relay.Relay(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	again, err := relay.Relay(t.Context(), c)
	if err != nil || again.ID != first.ID {
		t.Fatal("retry duplicated result", again, err)
	}
	if err := app.AuthorizeDelivery(t.Context(), first); err != nil {
		t.Fatal(err)
	}
	var payload conversation.OutboxPayload
	if err := json.Unmarshal(first.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	payload.TenantID = "another-tenant"
	changed := first
	changed.Payload, _ = json.Marshal(payload)
	if err := app.AuthorizeDelivery(t.Context(), changed); !errors.Is(err, conversation.ErrForbidden) {
		t.Fatal("cross-tenant send", err)
	}
	app.SetPlatformFlowAuthorizer(func(context.Context, conversation.OutboxPayload) (conversation.ChatLocator, error) {
		return conversation.ChatLocator{}, conversation.ErrForbidden
	})
	if err := app.AuthorizeDelivery(t.Context(), first); !errors.Is(err, conversation.ErrForbidden) {
		t.Fatal("revoked platform sent", err)
	}
}

func TestRevokedPlatformCompletionRecordsFailureOnce(t *testing.T) {
	app, _, _ := newGroupApplication(t)
	app.SetPlatformFlowAuthorizer(func(context.Context, conversation.OutboxPayload) (conversation.ChatLocator, error) {
		return conversation.ChatLocator{Provider: "lark", TenantID: "tenant-a"}, conversation.ErrForbidden
	})
	c := conversation.FlowCompletion{PlatformBotID: "platform-bot-revoked", ExternalUserID: "ou_me", WorkspaceID: "workspace-a", RunID: "revoked-run", ExecutionGeneration: 1, Status: "succeeded"}
	relay, err := conversation.NewFlowCompletionRelay(&testFlowCompletionSource{}, app, "")
	if err != nil {
		t.Fatal(err)
	}
	first, err := relay.Relay(t.Context(), c)
	if err != nil || first.State != conversation.OutboxDeadLetter || first.LastError == "" {
		t.Fatal(first, err)
	}
	again, err := relay.Relay(t.Context(), c)
	if err != nil || again.ID != first.ID {
		t.Fatal("revoked target kept requeueing", again, err)
	}
}
