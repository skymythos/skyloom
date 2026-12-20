package application

import (
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
)

func TestGroupCollectionPreservesUnsupportedMessagesAndRejectsGovernanceDenied(t *testing.T) {
	t.Parallel()
	b, g, p, c := groupIMFixture(t)
	e := conversation.InboundEvent{Provider: c.Provider, TenantID: c.TenantID, ChatType: conversation.ChatTypeGroup, ExternalChatID: "im-group", ExternalMessageID: "image", SenderExternalID: "unbound", UnsupportedContent: true, MentionedBot: true}
	if err := b.observe(t.Context(), c, e); err != nil {
		t.Fatal(err)
	}
	s, err := b.groups.Context(t.Context(), p, groups.ReadRequest{GroupChatID: g.ID, TopicID: g.TopicID})
	if err != nil || len(s.Messages) != 1 || !s.Messages[0].UnsupportedContent {
		t.Fatal(s, err)
	}
	b.allowlist = groupIMAllowlist(false)
	e.ExternalMessageID = "denied"
	if err = b.observe(t.Context(), c, e); err != nil {
		t.Fatal(err)
	}
	s, err = b.groups.Context(t.Context(), p, groups.ReadRequest{GroupChatID: g.ID, TopicID: g.TopicID})
	if err != nil || s.CutoffSeq != 1 {
		t.Fatal(s, err)
	}
}
