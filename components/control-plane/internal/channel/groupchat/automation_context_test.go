package groupchat

import (
	"testing"
)

// 确认消息前的讨论固定下来；后来的发言不进入旧调用，控制命令也不污染讨论摘要。
func TestAutomationDiscussionFreezesAtTriggerMessage(t *testing.T) {
	s, _, p, _ := serviceFixture(t)
	r := collectionRequest()
	r.ExternalThreadID = "automation-root"
	r.ExternalMessageID = "root-command"
	r.Text = "/automation plan repair PR"
	if _, err := s.Collect(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	group, err := s.EnsureVerifiedChannel(t.Context(), p, r.Channel, p.WorkspaceIDs[0])
	if err != nil {
		t.Fatal(err)
	}
	r.ExternalMessageID = "discussion"
	r.Text = "需要测试取消和重试"
	if _, err = s.Collect(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	r.ExternalMessageID = "confirm"
	r.Text = "/automation run plan-123"
	if _, err = s.Collect(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	topic, err := s.EnsureTopic(t.Context(), p, group.ID, r.ExternalThreadID)
	if err != nil {
		t.Fatal(err)
	}
	r.ExternalMessageID = "after-confirm"
	r.Text = "下一轮再处理超时"
	if _, err = s.Collect(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	snap, err := s.Context(t.Context(), p, ReadRequest{GroupChatID: group.ID, TopicID: topic.ID, DiscussionOnly: true, CutoffMessageID: "confirm"})
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Messages) != 1 || snap.Messages[0].Text != "需要测试取消和重试" {
		t.Fatalf("wrong cutoff: %+v", snap.Messages)
	}
	again, err := s.Context(t.Context(), p, ReadRequest{GroupChatID: group.ID, TopicID: topic.ID, DiscussionOnly: true, CutoffMessageID: "confirm"})
	if err != nil || again.Digest != snap.Digest {
		t.Fatal("retry changed snapshot", err)
	}
	latest, err := s.Context(t.Context(), p, ReadRequest{GroupChatID: group.ID, TopicID: topic.ID, DiscussionOnly: true})
	if err != nil || len(latest.Messages) != 2 {
		t.Fatal(latest, err)
	}
}

func TestAutomationOriginalMessageReadIsScopedToItsParentTopic(t *testing.T) {
	s, _, p, _ := serviceFixture(t)
	r := collectionRequest()
	r.Text = "原始需求：覆盖取消和恢复"
	first, err := s.Collect(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	g, err := s.EnsureVerifiedChannel(t.Context(), p, r.Channel, p.WorkspaceIDs[0])
	if err != nil {
		t.Fatal(err)
	}
	root, topic, err := s.ExternalMessage(t.Context(), p, g.ID, r.ExternalMessageID)
	if err != nil || root.MessageID != first.Event.MessageID || topic == "" {
		t.Fatal(root, topic, err)
	}
	r.ExternalMessageID = "other-message"
	r.Channel.ExternalGroupID = "other-group"
	_, err = s.Collect(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.ExternalMessage(t.Context(), p, g.ID, r.ExternalMessageID); err == nil {
		t.Fatal("cross-group message exposed")
	}
}
