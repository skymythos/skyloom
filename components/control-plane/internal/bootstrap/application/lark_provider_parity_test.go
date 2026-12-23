package application

import (
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
)

func TestGroupCollectionProviderParity(t *testing.T) {
	t.Parallel()
	for _, provider := range []string{"lark", "feishu", "slack", "wecom", "dingtalk"} {
		t.Run(provider, func(t *testing.T) {
			bridge, _, principal, config := groupIMFixture(t)
			config.Provider = provider
			event := conversation.InboundEvent{
				Provider: provider, TenantID: config.TenantID,
				ExternalChatID: "parity-group", ExternalMessageID: "message",
				ExternalThreadID: "message", EventID: "event",
				SenderExternalID: "unlinked", ChatType: conversation.ChatTypeGroup,
				Text: "其他群成员补充的验收约束",
			}
			store := &platformChannelStore{}
			hook := (&larkPlatformChannel{store: store, groupChats: bridge}).hook(config)
			for range 2 {
				if _, handled, err := hook(t.Context(), event); err != nil || !handled {
					t.Fatalf("handled=%v error=%v", handled, err)
				}
			}
			channel := bridge.collectionChannel(config, event.ExternalChatID)
			group, err := bridge.groups.EnsureVerifiedChannel(t.Context(), principal, channel, "workspace")
			if err != nil {
				t.Fatal(err)
			}
			snapshot, err := bridge.groups.Context(t.Context(), principal, groups.ReadRequest{GroupChatID: group.ID, TopicID: group.TopicID})
			if err != nil || len(snapshot.Messages) != 1 {
				t.Fatalf("shared discussion missing or duplicated: messages=%d error=%v", len(snapshot.Messages), err)
			}
			message := snapshot.Messages[0]
			if message.Text != event.Text || message.ExternalAuthor == nil || message.ExternalAuthor.Provider != provider || message.ExternalAuthor.Subject != "unlinked" || len(store.enqueued) != 0 {
				t.Fatalf("ordinary discussion changed identity or launched execution: %+v", message)
			}
		})
	}
}
