package groupchat

import (
	"errors"
	"sync"
	"testing"
	"time"

	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
)

func collectionRequest() CollectRequest {
	return CollectRequest{Channel: Channel{NamespaceID: "org:lark", Provider: "lark", InstallationID: "trusted-app", ExternalGroupID: "original-group"}, Author: gc.ExternalAuthor{Provider: "lark", TenantID: "tenant", AppID: "app", Subject: "unbound-reader"}, ExternalMessageID: "message1", Text: "未绑定成员提出的关键结论"}
}

func TestCollectionBeforeBindingAndAuthorizedInvocation(t *testing.T) {
	for _, provider := range []string{"lark", "feishu", "slack", "wecom", "dingtalk"} {
		t.Run(provider, func(t *testing.T) { testCollectionBeforeBinding(t, provider) })
	}
}

func testCollectionBeforeBinding(t *testing.T, provider string) {
	s, _, p, _ := serviceFixture(t)
	r := collectionRequest()
	r.Channel.Provider, r.Author.Provider = provider, provider
	r.Channel.NamespaceID = "org:" + provider
	first, err := s.Collect(t.Context(), r)
	if err != nil || first.Event.SenderID != "" || first.Event.ExternalAuthor.Subject != r.Author.Subject {
		t.Fatalf("author: %+v %v", first, err)
	}
	id, topic, err := s.ResolveChannel(t.Context(), r.Channel)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Get(t.Context(), p, id); !errors.Is(err, ErrForbidden) {
		t.Fatal("collector granted Fusion membership", err)
	}
	r.Author.Subject = "initiator"
	r.ExternalMessageID = "message2"
	r.Text = "请结合大家的观点调研"
	r.ExternalThreadID = r.ExternalMessageID
	// 回复位置不能把输入移到一个新话题；适配器传入空 input thread。
	r.ExternalThreadID = ""
	second, err := s.Collect(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	g, err := s.EnsureVerifiedChannel(t.Context(), p, r.Channel, "workspace-a")
	if err != nil || g.Membership.HistoryFrom != 1 {
		t.Fatal(g, err)
	}
	request := IngressRequest{Channel: r.Channel, ExternalAuthor: &r.Author, ExternalMessageID: r.ExternalMessageID, Text: r.Text, TargetActorID: "employee", Invocation: &InvocationSource{Provider: provider, InstallationID: r.Channel.InstallationID, ExternalGroupID: r.Channel.ExternalGroupID, ExternalMessageID: r.ExternalMessageID, ExternalThreadID: r.ExternalMessageID, ReplyInThread: true, SenderID: r.Author.Subject, TenantID: r.Author.TenantID, AppID: r.Author.AppID}}
	if _, err = s.Ingress(t.Context(), p, request); err != nil {
		t.Fatal(err)
	}
	job, ok, err := s.ClaimInvocation(t.Context(), provider, r.Channel.InstallationID, time.Minute)
	if err != nil || !ok || job.OwnerID != p.SubjectID || job.TopicID != topic || !job.Source.ReplyInThread {
		t.Fatal(job, ok, err)
	}
	if _, err = s.ExecutionMessage(t.Context(), p, id, topic, second.Event.MessageID, "employee", second.Event.Seq); err != nil {
		t.Fatal(err)
	}
	snapshot, err := s.Context(t.Context(), p, ReadRequest{GroupChatID: id, TopicID: topic})
	if err != nil || len(snapshot.Messages) != 2 || snapshot.Messages[0].Text != first.Event.Text || snapshot.Messages[1].SenderID != "" {
		t.Fatal(snapshot, err)
	}
	if _, err = s.ExecutionMessage(t.Context(), p, id, topic, first.Event.MessageID, "employee", 2); !errors.Is(err, ErrForbidden) {
		t.Fatal("ordinary participant became invoker", err)
	}
	request.ExternalAuthor.Subject = "forged"
	if _, err = s.Ingress(t.Context(), p, request); !errors.Is(err, ErrInvalid) {
		t.Fatal("forged author accepted", err)
	}
}

func TestCollectionReplayIsolationAndBodyFailure(t *testing.T) {
	s, b, p, _ := serviceFixture(t)
	r := collectionRequest()
	// JSON omitempty 将空 slice 恢复为 nil；无附件的供应商重投仍是同一消息。
	r.Attachments = []gc.Attachment{}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, err := s.Collect(t.Context(), r); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	id, topic, err := s.ResolveChannel(t.Context(), r.Channel)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.EnsureVerifiedChannel(t.Context(), p, r.Channel, "workspace-a"); err != nil {
		t.Fatal(err)
	}
	shot, err := s.Context(t.Context(), p, ReadRequest{GroupChatID: id, TopicID: topic})
	if err != nil || shot.CutoffSeq != 1 {
		t.Fatal(shot, err)
	}
	r.Author.Subject = "forged"
	if _, err = s.Collect(t.Context(), r); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	r.Author.AppID = "second-app"
	r.Channel.InstallationID = "second-installation"
	if result, e := s.Collect(t.Context(), r); e != nil || !result.Replayed {
		t.Fatal(result, e)
	}
	r.Text = "篡改"
	if _, err = s.Collect(t.Context(), r); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	r.ExternalMessageID = "new-message"
	b.fail = true
	if _, err = s.Collect(t.Context(), r); err == nil {
		t.Fatal("body outage committed index")
	}
	b.fail = false
	shot, err = s.Context(t.Context(), p, ReadRequest{GroupChatID: id, TopicID: topic})
	if err != nil || shot.CutoffSeq != 1 {
		t.Fatal(shot, err)
	}
	r.Channel.NamespaceID = ""
	if _, err = s.Collect(t.Context(), r); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}
