package application

import (
	"errors"
	"testing"

	bot "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

func TestGroupLifecycleOnlyAcceptsExactTrustedDisbandedEvent(t *testing.T) {
	t.Parallel()
	f := newGroupExecutionFixture(t)
	store := bot.NewPostgresStore(f.x.receipts.(postgresGroupExecutions).pool)
	if err := store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	bootstrap := larkChannelBootstrap{Provider: "lark", OrganizationID: "org", TenantID: "tenant", AppID: "app"}
	channel := &larkPlatformChannel{groupChats: &groupChatIM{groups: f.service}, store: store}
	callback := channel.groupLifecycle(bootstrap)
	base := imgateway.GroupLifecycleEvent{Provider: "lark", TenantID: "tenant", AppID: "app", ExternalChatID: "chat", Kind: imgateway.GroupLifecycleDisbanded}
	for _, change := range []func(*imgateway.GroupLifecycleEvent){
		func(e *imgateway.GroupLifecycleEvent) { e.Kind = "bot_removed" },
		func(e *imgateway.GroupLifecycleEvent) { e.Kind = "permission_denied" },
		func(e *imgateway.GroupLifecycleEvent) { e.Provider = "feishu" },
		func(e *imgateway.GroupLifecycleEvent) { e.TenantID = "other" },
		func(e *imgateway.GroupLifecycleEvent) { e.AppID = "other" },
		func(e *imgateway.GroupLifecycleEvent) { e.ExternalChatID = "" },
	} {
		event := base
		change(&event)
		if err := callback(t.Context(), event); !errors.Is(err, imgateway.ErrForbidden) {
			t.Fatalf("untrusted event accepted: %+v %v", event, err)
		}
	}
	if pending, err := store.PendingGroupPurges(t.Context(), 100); err != nil || len(pending) != 0 {
		t.Fatalf("untrusted event enqueued: %v %v", pending, err)
	}
	if err := callback(t.Context(), base); err != nil {
		t.Fatal(err)
	}
	pending, err := store.PendingGroupPurges(t.Context(), 100)
	if err != nil || len(pending) != 1 {
		t.Fatalf("missing durable purge: %v %v", pending, err)
	}
	request := pending[0]
	if request.NamespaceID != groups.ChannelNamespace("lark", "org", "tenant") || request.InstallationID != groupChatInstallation(bootstrap) || request.ChatID != "chat" {
		t.Fatalf("purge lost trusted namespace: %+v", request)
	}
	if err := callback(t.Context(), base); err != nil {
		t.Fatalf("replay failed: %v", err)
	}
}
