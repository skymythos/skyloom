package groupchat

import (
	"errors"
	"testing"
	"time"
)

// 同一真人消息被两个应用观察：共享正文一次、各安装执行一次，外送保持触发 Bot。
func TestSharedChannelBotsDeduplicateAndFreezeDelivery(t *testing.T) {
	s, _, p, _ := serviceFixture(t)
	ctx := t.Context()
	root := Channel{NamespaceID: "org-a", Provider: "feishu", InstallationID: "installation:root", ExternalGroupID: "chat"}
	role := root
	role.InstallationID = "role-installation:expert"
	g, err := s.EnsureVerifiedChannel(ctx, p, root, "workspace-a")
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.EnsureVerifiedChannel(ctx, p, role, "workspace-a")
	if err != nil || second.ID != g.ID {
		t.Fatalf("split group: %s %v", second.ID, err)
	}
	// 先没有 @ 的 root 回调；随后 role 和 root 各自恢复自己的目标。
	request := IngressRequest{Channel: root, ExternalMessageID: "im-1", Text: "@root @expert compare"}
	first, err := s.Ingress(ctx, p, request)
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range []Channel{role, root} {
		request.Channel = route
		request.TargetActorID = route.InstallationID
		request.Invocation = &InvocationSource{Provider: route.Provider, InstallationID: route.InstallationID, TenantID: "tenant", OrganizationID: "org-a", ExternalGroupID: "chat", ExternalMessageID: "im-1", SenderID: "human"}
		for range 2 {
			again, err := s.Ingress(ctx, p, request)
			if err != nil || !again.Replayed || again.Event.MessageID != first.Event.MessageID {
				t.Fatalf("callback: %+v %v", again, err)
			}
		}
		job, ok, err := s.ClaimInvocation(ctx, route.Provider, route.InstallationID, time.Minute)
		if err != nil || !ok || job.EmployeeID != route.InstallationID || job.MessageID != first.Event.MessageID {
			t.Fatalf("job: %+v %v %v", job, ok, err)
		}
		if _, ok, err = s.ClaimInvocation(ctx, route.Provider, route.InstallationID, time.Minute); err != nil || ok {
			t.Fatalf("duplicate job: %v %v", ok, err)
		}
		if _, err = s.ExecutionMessage(ctx, p, g.ID, g.TopicID, first.Event.MessageID, route.InstallationID, first.Event.Seq); err != nil {
			t.Fatalf("second target authority: %v", err)
		}
		_, err = s.SendAgent(ctx, p, SendAgentRequest{SendRequest: SendRequest{GroupChatID: g.ID, TopicID: g.TopicID, Text: "reply " + route.InstallationID, ReplyTo: first.Event.MessageID, IdempotencyKey: route.InstallationID}, EmployeeID: route.InstallationID})
		if err != nil {
			t.Fatal(err)
		}
	}
	roleRoute, err := s.ReplyChannel(ctx, p, g.ID, first.Event.MessageID, role.InstallationID)
	if err != nil || roleRoute == nil || roleRoute.InstallationID != role.InstallationID {
		t.Fatalf("role summary route: %+v %v", roleRoute, err)
	}
	if _, err = s.SendAgent(ctx, p, SendAgentRequest{SendRequest: SendRequest{GroupChatID: g.ID, TopicID: g.TopicID, Text: "role-summary", ReplyTo: first.Event.MessageID, IdempotencyKey: "role-summary", DeliveryChannel: roleRoute}, EmployeeID: root.InstallationID}); err != nil {
		t.Fatal(err)
	}
	web, err := s.Send(ctx, p, SendRequest{GroupChatID: g.ID, TopicID: g.TopicID, Text: "web message", IdempotencyKey: "web"})
	if err != nil {
		t.Fatal(err)
	}
	deliveries, err := s.Outbox(ctx, 20)
	if err != nil || len(deliveries) != 4 {
		t.Fatalf("broadcast: %+v %v", deliveries, err)
	}
	for _, d := range deliveries {
		expected := d.Event.ActorID
		if expected == "" {
			expected = root.InstallationID
		}
		if d.Event.Text == "role-summary" {
			expected = role.InstallationID
		}
		if d.Channel.InstallationID != expected {
			t.Fatalf("wrong bot: %+v", d)
		}
		claimed, err := s.ClaimDelivery(ctx, p, g.ID, d.Seq, d.TopicID)
		if err != nil || claimed.Channel.InstallationID != expected {
			t.Fatalf("claim changed bot: %+v %v", claimed, err)
		}
	}
	if web.DeliveryState != "pending" {
		t.Fatal(web)
	}
	var n int
	var external string
	var created time.Time
	if err = s.db.QueryRow(ctx, `SELECT count(*) FROM fusion_group_events WHERE source='im'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("events %d %v", n, err)
	}
	if err = s.db.QueryRow(ctx, `SELECT external_message_id,created_at FROM fusion_group_events WHERE source='im'`).Scan(&external, &created); err != nil || external != "im-1" || created.IsZero() {
		t.Fatalf("metadata %s %v", external, err)
	}
	request.Text = "different body"
	if _, err = s.Ingress(ctx, p, request); !errors.Is(err, ErrConflict) {
		t.Fatalf("body conflict lost: %v", err)
	}
	request.Text = "@root @expert compare"
	request.Invocation.ConnectionRevision++
	request.Invocation.CredentialVersion++
	if _, err = s.Ingress(ctx, p, request); err != nil {
		t.Fatalf("credential rotation changed identity: %v", err)
	}
	other := person("bob", "workspace-a")
	if _, err = s.EnsureVerifiedChannel(ctx, other, role, "workspace-a"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Ingress(ctx, other, request); !errors.Is(err, ErrConflict) {
		t.Fatalf("sender conflict lost: %v", err)
	}
	if err = Migrate(ctx, s.db); err != nil {
		t.Fatalf("repeat migration: %v", err)
	}
}

func TestSharedChannelNamespaceIsolationAndRouteRebind(t *testing.T) {
	s, _, p, _ := serviceFixture(t)
	ctx := t.Context()
	c := Channel{NamespaceID: ChannelNamespace("feishu", "org-a", "app-scope"), Provider: "feishu", InstallationID: "one", ExternalGroupID: "chat"}
	g, err := s.EnsureVerifiedChannel(ctx, p, c, "workspace-a")
	if err != nil {
		t.Fatal(err)
	}
	c.InstallationID = "binding-generation-two"
	next, err := s.EnsureVerifiedChannel(ctx, p, c, "workspace-a")
	if err != nil || next.ID != g.ID {
		t.Fatalf("rebind split group: %+v %v", next, err)
	}
	c.NamespaceID = "org-b"
	c.InstallationID = "other-org"
	different, err := s.EnsureVerifiedChannel(ctx, p, c, "workspace-a")
	if err != nil || different.ID == g.ID {
		t.Fatalf("org isolation: %+v %v", different, err)
	}
	c.InstallationID = "one"
	if _, err = s.EnsureVerifiedChannel(ctx, p, c, "workspace-a"); !errors.Is(err, ErrConflict) {
		t.Fatalf("stolen install: %v", err)
	}
	if _, _, err = s.ResolveChannel(ctx, c); !errors.Is(err, ErrNotFound) {
		t.Fatalf("namespace crossed: %v", err)
	}
	c.Provider = "slack"
	c.NamespaceID = ChannelNamespace("slack", "org-a", "workspace-a")
	c.InstallationID = "slack-a"
	slack, err := s.EnsureVerifiedChannel(ctx, p, c, "workspace-a")
	if err != nil {
		t.Fatal(err)
	}
	c.NamespaceID = ChannelNamespace("slack", "org-a", "workspace-b")
	c.InstallationID = "slack-b"
	another, err := s.EnsureVerifiedChannel(ctx, p, c, "workspace-a")
	if err != nil || slack.ID == another.ID {
		t.Fatalf("slack workspace isolation: %+v %v", another, err)
	}
}

// 新默认 Bot 上线不会改变在途消息及修订的卡片归属，也不会释放第二份待投递。
func TestSharedChannelAddingDefaultBotKeepsExistingOutbox(t *testing.T) {
	s, _, p, _ := serviceFixture(t)
	ctx := t.Context()
	role := Channel{NamespaceID: "org", Provider: "feishu", InstallationID: "role-installation:only", ExternalGroupID: "chat"}
	g, err := s.EnsureVerifiedChannel(ctx, p, role, "workspace-a")
	if err != nil {
		t.Fatal(err)
	}
	first := send(t, s, p, g, "before-root", "original")
	root := role
	root.InstallationID = "installation:root"
	if _, err = s.EnsureVerifiedChannel(ctx, p, root, "workspace-a"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Revise(ctx, p, RevisionRequest{SendRequest: SendRequest{GroupChatID: g.ID, TopicID: g.TopicID, Text: "edited", IdempotencyKey: "edit"}, MessageID: first.Event.MessageID, ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	pending, err := s.OutboxForInstallation(ctx, role.Provider, role.InstallationID, 20)
	if err != nil || len(pending) != 2 {
		t.Fatalf("lost old bot route %+v %v", pending, err)
	}
	pending, err = s.OutboxForInstallation(ctx, root.Provider, root.InstallationID, 20)
	if err != nil || len(pending) != 0 {
		t.Fatalf("broadcast old card %+v %v", pending, err)
	}
}

// Root 先普通记录，Role 后要求thread：只有Role回复线程，Root仍在主群，重复回调不切换策略。
func TestSharedChannelBotsFreezeIndependentThreadPolicies(t *testing.T) {
	s, _, p, _ := serviceFixture(t)
	ctx := t.Context()
	root := Channel{NamespaceID: "org", Provider: "feishu", InstallationID: "installation:root", ExternalGroupID: "chat"}
	role := root
	role.InstallationID = "role-installation:role"
	g, err := s.EnsureVerifiedChannel(ctx, p, root, "workspace-a")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.EnsureVerifiedChannel(ctx, p, role, "workspace-a"); err != nil {
		t.Fatal(err)
	}
	first, err := s.Ingress(ctx, p, IngressRequest{Channel: root, ExternalMessageID: "message", Text: "same"})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []Channel{role, root} {
		in := IngressRequest{Channel: c, ExternalMessageID: "message", Text: "same", TargetActorID: c.InstallationID, Invocation: &InvocationSource{Provider: c.Provider, InstallationID: c.InstallationID, ExternalGroupID: c.ExternalGroupID, ExternalMessageID: "message", ExternalThreadID: "message", SenderID: "human", TenantID: "tenant", ReplyInThread: c == role}}
		if c == role {
			in.ExternalThreadID = "message"
		}
		if _, err = s.Ingress(ctx, p, in); err != nil {
			t.Fatal(err)
		}
		route, err := s.ReplyChannel(ctx, p, g.ID, first.Event.MessageID, c.InstallationID)
		if err != nil {
			t.Fatal(err)
		}
		reply, err := s.SendAgent(ctx, p, SendAgentRequest{SendRequest: SendRequest{GroupChatID: g.ID, TopicID: g.TopicID, ReplyTo: first.Event.MessageID, Text: "summary", IdempotencyKey: c.InstallationID, DeliveryChannel: route}, EmployeeID: "root-author"})
		if err != nil {
			t.Fatal(err)
		}
		out, err := s.OutboxForInstallation(ctx, c.Provider, c.InstallationID, 10)
		if err != nil || len(out) != 1 {
			t.Fatalf("outbox %+v %v", out, err)
		}
		expected := ""
		if c == role {
			expected = "message"
		}
		if out[0].ExternalThreadID != expected {
			t.Fatalf("wrong thread %+v", out[0])
		}
		claimed, err := s.ClaimDelivery(ctx, p, g.ID, reply.Event.Seq, g.TopicID)
		if err != nil || claimed.ExternalThreadID != expected {
			t.Fatalf("claim thread %+v %v", claimed, err)
		}
	}
	if err = Migrate(ctx, s.db); err != nil {
		t.Fatal(err)
	}
	out, err := s.Outbox(ctx, 10)
	if err != nil || len(out) != 2 {
		t.Fatalf("migration outbox %+v %v", out, err)
	}
	for _, d := range out {
		if d.Channel.InstallationID == role.InstallationID && d.ExternalThreadID != "message" {
			t.Fatalf("migration replaced frozen thread %+v", d)
		}
	}
}
