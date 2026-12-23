package groupchat

import (
	"errors"
	"testing"
)

func legacyGroups(t *testing.T) (*Service, Group, Group, Channel, Channel) {
	t.Helper()
	s, _, p, root := serviceFixture(t)
	role, err := s.Create(t.Context(), p, CreateRequest{Name: "same IM group", WorkspaceID: "workspace-a", IdempotencyKey: "role-group"})
	if err != nil {
		t.Fatal(err)
	}
	rc := Channel{Provider: "feishu", InstallationID: "installation:root", ExternalGroupID: "same-chat"}
	pc := Channel{Provider: "feishu", InstallationID: "role-installation:professional", ExternalGroupID: "same-chat"}
	for _, pair := range []struct {
		g Group
		c Channel
	}{{root, rc}, {role, pc}} {
		if err = s.BindChannel(t.Context(), p, pair.g.ID, pair.c); err != nil {
			t.Fatal(err)
		}
	}
	return s, root, role, rc, pc
}

func legacyInput(t *testing.T, s *Service, c Channel, message, employee string) SendResult {
	t.Helper()
	source := InvocationSource{Provider: c.Provider, InstallationID: c.InstallationID, OrganizationID: "organization", TenantID: "legacy-tenant", ExternalGroupID: c.ExternalGroupID, ExternalMessageID: message, SenderID: "im-alice"}
	r, err := s.Ingress(t.Context(), person("alice", "workspace-a"), IngressRequest{Channel: c, ExternalMessageID: message, Text: "shared " + message, TargetActorID: employee, Invocation: &source})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestLegacyConsolidationPreservesReceiptsAndInFlightOutput(t *testing.T) {
	s, root, role, rc, pc := legacyGroups(t)
	ctx := t.Context()
	p := person("alice", "workspace-a")
	rInput := legacyInput(t, s, rc, "root-message", "root")
	pInput := legacyInput(t, s, pc, "role-message", "professional")
	oldRequest := SendAgentRequest{SendRequest: SendRequest{GroupChatID: role.ID, TopicID: role.TopicID, Text: "original output", ReplyTo: pInput.Event.MessageID, IdempotencyKey: "old-output"}, EmployeeID: "professional"}
	old, err := s.SendAgent(ctx, p, oldRequest)
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := s.ClaimDelivery(ctx, p, role.ID, old.Event.Seq, role.TopicID)
	if err != nil {
		t.Fatal(err)
	}
	if claimed.Channel.InstallationID != pc.InstallationID {
		t.Fatal("wrong original bot")
	}
	original, err := s.Context(ctx, p, ReadRequest{GroupChatID: role.ID, TopicID: role.TopicID})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.ConsolidateLegacyChannels(ctx); err != nil {
		t.Fatal(err)
	}
	groups, total, err := s.List(ctx, p, 1, 100)
	if err != nil || total != 1 || len(groups) != 1 || groups[0].ID != root.ID {
		t.Fatalf("directory: %+v %d %v", groups, total, err)
	}
	for _, c := range []Channel{rc, pc} {
		id, _, e := s.ResolveChannel(ctx, c)
		if e != nil || id != root.ID {
			t.Fatalf("route: %s %v", id, e)
		}
	}
	history, err := s.Messages(ctx, p, ReadRequest{GroupChatID: root.ID, TopicID: root.TopicID})
	if err != nil || len(history.Events) != 3 || history.DeliveryStates[old.Event.MessageID] != "unknown" {
		t.Fatalf("history: %+v %v", history, err)
	}
	if history.Events[0].MessageID != rInput.Event.MessageID || history.Events[1].MessageID != pInput.Event.MessageID || history.Events[2].MessageID != old.Event.MessageID {
		t.Fatal("original message identities changed")
	}
	// 复制不产生第二份外送。未知结果的旧claim及native上下文继续保留。
	out, err := s.OutboxForInstallation(ctx, pc.Provider, pc.InstallationID, 100)
	if err != nil || len(out) != 1 || out[0].TopicID != role.TopicID {
		t.Fatalf("duplicated delivery: %+v %v", out, err)
	}
	after, err := s.Context(ctx, p, ReadRequest{GroupChatID: role.ID, TopicID: role.TopicID})
	if err != nil || after.SnapshotID != original.SnapshotID {
		t.Fatal("legacy frozen context changed")
	}
	replay, err := s.SendAgent(ctx, p, oldRequest)
	if err != nil || !replay.Replayed || replay.Event.MessageID != old.Event.MessageID || replay.Event.Seq != 3 {
		t.Fatalf("old output replay: %+v %v", replay, err)
	}
	changed := oldRequest
	changed.Text = "different output"
	if _, err = s.SendAgent(ctx, p, changed); !errors.Is(err, ErrConflict) {
		t.Fatalf("changed replay accepted: %v", err)
	}
	if err = s.RecordDelivery(ctx, role.ID, old.Event.Seq, "delivered", "provider-output", role.TopicID); err != nil {
		t.Fatal(err)
	}
	history, err = s.Messages(ctx, p, ReadRequest{GroupChatID: root.ID, TopicID: root.TopicID, AfterSeq: 3})
	if err != nil || history.DeliveryStates[old.Event.MessageID] != "delivered" {
		t.Fatalf("delivery status diverged: %+v %v", history, err)
	}
	// 原执行在切换之后完成：公开输出进入统一群，仍经原Role Bot发送。
	newRequest := oldRequest
	newRequest.IdempotencyKey = "late-output"
	newRequest.Text = "late output"
	newOutput, err := s.SendAgent(ctx, p, newRequest)
	if err != nil || newOutput.Event.Seq != 4 {
		t.Fatalf("in-flight output: %+v %v", newOutput, err)
	}
	out, err = s.OutboxForInstallation(ctx, pc.Provider, pc.InstallationID, 100)
	if err != nil || len(out) != 1 || out[0].GroupChatID != root.ID {
		t.Fatalf("lost original route: %+v %v", out, err)
	}
	if err = s.ConsolidateLegacyChannels(ctx); err != nil {
		t.Fatal(err)
	}
	current, err := s.Context(ctx, p, ReadRequest{GroupChatID: root.ID, TopicID: root.TopicID})
	if err != nil || current.CutoffSeq != 4 {
		t.Fatalf("reconcile not idempotent: %+v %v", current, err)
	}
}

func TestLegacyConsolidationDoesNotUnionDifferentAudience(t *testing.T) {
	s, root, role, rc, pc := legacyGroups(t)
	ctx := t.Context()
	p := person("alice", "workspace-a")
	legacyInput(t, s, rc, "root-message", "root")
	legacyInput(t, s, pc, "role-message", "professional")
	if _, err := s.SetMember(ctx, p, MemberRequest{GroupChatID: role.ID, ExpectedRevision: role.AudienceRevision, Member: Member{UserID: "bob", WorkspaceID: "workspace-b", Read: true, HistoryFrom: 1}}); err != nil {
		t.Fatal(err)
	}
	if err := s.ConsolidateLegacyChannels(ctx); err != nil {
		t.Fatal(err)
	}
	_, total, err := s.List(ctx, p, 1, 100)
	if err != nil || total != 2 {
		t.Fatalf("different audiences merged: %d %v", total, err)
	}
	if _, err = s.Get(ctx, person("bob", "workspace-b"), root.ID); !errors.Is(err, ErrForbidden) {
		t.Fatal("private history exposed")
	}
}

func TestLegacyConsolidationRollsBackUnavailableBodies(t *testing.T) {
	s, root, role, rc, pc := legacyGroups(t)
	ctx := t.Context()
	p := person("alice", "workspace-a")
	legacyInput(t, s, rc, "root-message", "root")
	legacyInput(t, s, pc, "role-message", "professional")
	s.bodies.(*fileBodies).fail = true
	if err := s.ConsolidateLegacyChannels(ctx); err == nil {
		t.Fatal("missing body was marked complete")
	}
	s.bodies.(*fileBodies).fail = false
	_, total, err := s.List(ctx, p, 1, 100)
	if err != nil || total != 2 {
		t.Fatal("failed import hid legacy group")
	}
	id, _, err := s.ResolveChannel(ctx, pc)
	if err != nil || id != role.ID {
		t.Fatal("failed import changed route")
	}
	if g, err := s.Get(ctx, p, root.ID); err != nil || g.CommittedSeq != 1 {
		t.Fatal("failed import advanced watermark")
	}
}

func TestLegacyBookmarksMapTopicsAndHonorCanonicalRevocation(t *testing.T) {
	s, root, role, rc, pc := legacyGroups(t)
	ctx := t.Context()
	p := person("alice", "workspace-a")
	legacyInput(t, s, rc, "root-message", "root")
	legacyInput(t, s, pc, "role-message", "professional")
	oldTopic, err := s.EnsureTopic(ctx, p, role.ID, "explicit-thread")
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range []Group{root, role} {
		if _, err = s.SetMember(ctx, p, MemberRequest{GroupChatID: g.ID, ExpectedRevision: g.AudienceRevision, Member: Member{UserID: "bob", WorkspaceID: "workspace-b", Read: true, Write: true, HistoryFrom: 1}}); err != nil {
			t.Fatal(err)
		}
	}
	if err = s.ConsolidateLegacyChannels(ctx); err != nil {
		t.Fatal(err)
	}
	bookmark, err := s.Get(ctx, p, role.ID)
	if err != nil || bookmark.CanonicalGroupChatID != root.ID || bookmark.CanonicalTopicID != root.TopicID {
		t.Fatalf("default bookmark: %+v %v", bookmark, err)
	}
	selected, err := s.GetTopic(ctx, p, role.ID, oldTopic.ID)
	if err != nil || selected.CanonicalGroupChatID != root.ID || selected.CanonicalTopicID == "" || selected.CanonicalTopicID == root.TopicID {
		t.Fatalf("selected bookmark: %+v %v", selected, err)
	}
	if _, err = s.Send(ctx, p, SendRequest{GroupChatID: role.ID, TopicID: role.TopicID, Text: "old browser", IdempotencyKey: "old-web"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("hidden group remained writable: %v", err)
	}
	current, err := s.Get(ctx, p, root.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.SetMember(ctx, p, MemberRequest{GroupChatID: root.ID, ExpectedRevision: current.AudienceRevision, Member: Member{UserID: "bob", WorkspaceID: "workspace-b", HistoryFrom: 1}}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Context(ctx, person("bob", "workspace-b"), ReadRequest{GroupChatID: role.ID, TopicID: role.TopicID}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("old bookmark bypassed revocation: %v", err)
	}
	current, err = s.Get(ctx, p, root.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.SetMember(ctx, p, MemberRequest{GroupChatID: root.ID, ExpectedRevision: current.AudienceRevision, Member: Member{UserID: "bob", WorkspaceID: "workspace-b", Read: true, Write: true, HistoryFrom: 2}}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Context(ctx, person("bob", "workspace-b"), ReadRequest{GroupChatID: role.ID, TopicID: role.TopicID}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("old bookmark bypassed history narrowing: %v", err)
	}
}

// 旧群有记忆时不自动建立 alias，避免目录隐藏该群而使持久记忆失去入口。
func TestLegacyConsolidationPreservesMemoryBearingGroup(t *testing.T) {
	s, root, role, rc, pc := legacyGroups(t)
	ctx := t.Context()
	p := person("alice", "workspace-a")
	legacyInput(t, s, rc, "root-message", "root")
	source := legacyInput(t, s, pc, "role-message", "professional")
	first, err := s.Remember(ctx, p, RememberRequest{GroupChatID: role.ID, Title: "群共同约定", Body: "发布先核对来源", Source: memorySourceFixture(source.Event, role.TopicID), IdempotencyKey: "remember"})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = s.ConsolidateLegacyChannels(ctx); err != nil {
			t.Fatal(err)
		}
		_, total, err := s.List(ctx, p, 1, 100)
		if err != nil || total != 2 {
			t.Fatalf("memory group hidden total=%d err=%v", total, err)
		}
		canonical, err := s.CanonicalGroupID(ctx, role.ID)
		if err != nil || canonical != role.ID {
			t.Fatalf("memory group aliased to %s: %v", canonical, err)
		}
		values, err := s.Memories(ctx, p, role.ID)
		if err != nil || len(values) != 1 || values[0].ID != first.ID || values[0].Source.TopicID != role.TopicID {
			t.Fatalf("memory unavailable %+v %v", values, err)
		}
		rootValues, err := s.Memories(ctx, p, root.ID)
		if err != nil || len(rootValues) != 0 {
			t.Fatalf("memory moved without migration %+v %v", rootValues, err)
		}
	}
}

func TestLegacyAliasedExecutionCannotCreateUnreachableMemory(t *testing.T) {
	s, _, role, rc, pc := legacyGroups(t)
	ctx := t.Context()
	p := person("alice", "workspace-a")
	legacyInput(t, s, rc, "root-message", "root")
	source := legacyInput(t, s, pc, "role-message", "professional")
	if err := s.ConsolidateLegacyChannels(ctx); err != nil {
		t.Fatal(err)
	}
	_, err := s.Remember(ctx, p, RememberRequest{GroupChatID: role.ID, Title: "历史执行的记忆", Body: "不应写到隐藏群", Source: memorySourceFixture(source.Event, role.TopicID), IdempotencyKey: "remember"})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("hidden alias accepted new memory: %v", err)
	}
}
