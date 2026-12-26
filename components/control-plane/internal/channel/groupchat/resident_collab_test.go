package groupchat

import (
	"errors"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
)

func TestPureAttachmentCollectionRecallMemoryInvalidationAndAgentHistoryFence(t *testing.T) {
	s, _, p, _ := serviceFixture(t)
	ctx := t.Context()

	platformChan := Channel{
		NamespaceID:         "org:feishu",
		Provider:            "feishu",
		InstallationID:      "installation:platform",
		ExternalGroupID:     "oc_collab_1",
		ChannelKind:         "platform_bot",
		IsPrimaryCollector:  true,
		GroupAllMsgVerified: true,
	}
	managedChan := Channel{
		NamespaceID:     "org:feishu",
		Provider:        "feishu",
		InstallationID:  "conn:fin-1",
		ExternalGroupID: "oc_collab_1",
		ChannelKind:     "managed_agent",
		ConnectionID:    "conn-fin-1",
		AgentID:         "agent-fin-1",
	}

	groupID, seq0, err := s.EnsureAgentChannel(ctx, platformChan, "")
	if err != nil || seq0 != 0 {
		t.Fatalf("EnsureAgentChannel platform = (%q, %d, %v)", groupID, seq0, err)
	}
	mergedID, _, err := s.EnsureAgentChannel(ctx, managedChan, "workspace-a")
	if err != nil || mergedID != groupID {
		t.Fatalf("EnsureAgentChannel managed merge = (%q, %v), want %q", mergedID, err, groupID)
	}
	primary, ok, err := s.GetPrimaryCollector(ctx, groupID)
	if err != nil || !ok || primary.ChannelKind != "platform_bot" {
		t.Fatalf("primary collector = (%+v, %v, %v)", primary, ok, err)
	}

	attachID := strings.Repeat("b", 64)
	pureAttachReq := CollectRequest{
		Channel:           platformChan,
		Author:            gc.ExternalAuthor{Provider: "feishu", TenantID: "t1", AppID: "cli_p", Subject: "ou_1"},
		ExternalMessageID: "om_pure_attach_1",
		Text:              "",
		Attachments: []gc.Attachment{{
			ID:          attachID,
			MessageID:   "om_pure_attach_1",
			ResourceKey: "file_key_1",
			Name:        "预算表.xlsx",
			Kind:        "file",
		}},
	}
	firstCollect, err := s.Collect(ctx, pureAttachReq)
	if err != nil || firstCollect.Event.Text != "[群附件: 预算表.xlsx]" {
		t.Fatalf("pure attachment collect = (%+v, %v)", firstCollect, err)
	}
	replayCollect, err := s.Collect(ctx, pureAttachReq)
	if err != nil || !replayCollect.Replayed {
		t.Fatalf("pure attachment replay = (%+v, %v)", replayCollect, err)
	}

	msg2Req := CollectRequest{
		Channel:           platformChan,
		Author:            gc.ExternalAuthor{Provider: "feishu", TenantID: "t1", AppID: "cli_p", Subject: "ou_2"},
		ExternalMessageID: "om_recalled_decision_2",
		Text:              "暂定每周五下午封版",
	}
	msg2, err := s.Collect(ctx, msg2Req)
	if err != nil {
		t.Fatal(err)
	}
	sysGroup, err := s.GetSystemGroup(ctx, groupID)
	if err != nil || sysGroup.BoundWorkspaceID != "workspace-a" {
		t.Fatalf("GetSystemGroup = (%+v, %v)", sysGroup, err)
	}

	memFromMsg2, err := s.RememberAsSystem(ctx, RememberRequest{
		GroupChatID:    groupID,
		Title:          "封版节奏",
		Body:           "每周五下午封版",
		Source:         memorySourceFixture(msg2.Event, sysGroup.TopicID),
		IdempotencyKey: "mem-msg2",
	}, 1)
	if err != nil {
		t.Fatal(err)
	}

	agentMsg, agentSrc, err := s.RecordAgentGroupMessage(ctx, AgentGroupMessageRequest{
		GroupChatID:       groupID,
		AgentKind:         "managed_agent",
		AgentID:           "agent-fin-1",
		ExternalMessageID: "om_agent_report_3",
		Text:              "周报结论：成本下降 12%",
		IdempotencyKey:    "sched-run-1",
	})
	if err != nil || agentMsg.Event.Seq != 3 {
		t.Fatalf("RecordAgentGroupMessage = (%+v, %+v, %v)", agentMsg, agentSrc, err)
	}
	_, err = s.RememberAsSystem(ctx, RememberRequest{
		GroupChatID:    groupID,
		Title:          "周报成本趋势",
		Body:           "成本下降 12%",
		Source:         agentSrc,
		IdempotencyKey: "mem-agent3",
	}, 1)
	if err != nil {
		t.Fatal(err)
	}

	lateAgentMems, err := s.MemoriesForAgent(ctx, groupID, 3)
	if err != nil || len(lateAgentMems) != 1 || lateAgentMems[0].Title != "周报成本趋势" {
		t.Fatalf("late agent history_from=3 leaked pre-join memory: %+v %v", lateAgentMems, err)
	}
	lateSnap, err := s.ReadGroupContextForAgent(ctx, AgentContextRequest{
		GroupChatID:      groupID,
		AgentHistoryFrom: 3,
		AfterSeq:         0,
	})
	if err != nil || len(lateSnap.Messages) != 1 || lateSnap.Messages[0].Seq != 3 {
		t.Fatalf("late agent context leaked pre-join messages: %+v %v", lateSnap, err)
	}

	allMemsBeforeRecall, err := s.MemoriesForAgent(ctx, groupID, 1)
	if err != nil || len(allMemsBeforeRecall) != 2 {
		t.Fatalf("MemoriesForAgent before recall = (%+v, %v)", allMemsBeforeRecall, err)
	}

	recalled, err := s.MarkExternalMessageRecalled(ctx, managedChan, "om_recalled_decision_2")
	if err != nil || !recalled {
		t.Fatalf("MarkExternalMessageRecalled = (%v, %v)", recalled, err)
	}
	allMemsAfterRecall, err := s.MemoriesForAgent(ctx, groupID, 1)
	if err != nil || len(allMemsAfterRecall) != 1 || allMemsAfterRecall[0].ID == memFromMsg2.ID {
		t.Fatalf("recalled message memory still visible: %+v %v", allMemsAfterRecall, err)
	}
	fullSnapAfterRecall, err := s.ReadGroupContextForAgent(ctx, AgentContextRequest{
		GroupChatID:      groupID,
		AgentHistoryFrom: 1,
		AfterSeq:         0,
	})
	if err != nil || len(fullSnapAfterRecall.Messages) != 2 {
		t.Fatalf("recalled message still in context: %+v %v", fullSnapAfterRecall, err)
	}
	incSnap, err := s.ReadGroupContextForAgent(ctx, AgentContextRequest{
		GroupChatID:      groupID,
		AgentHistoryFrom: 1,
		AfterSeq:         2,
	})
	if err != nil || len(incSnap.Messages) != 1 || incSnap.Messages[0].Seq != 3 {
		t.Fatalf("incremental AfterSeq=2 context = (%+v, %v)", incSnap, err)
	}

	elected, hasPrimary, err := s.ElectPrimaryCollector(ctx, groupID, []string{"conn-fin-1"}, false)
	if err != nil || !hasPrimary || elected.ConnectionID != "conn-fin-1" {
		t.Fatalf("ElectPrimaryCollector failover = (%+v, %v, %v)", elected, hasPrimary, err)
	}

	wsAdmin := iam.Principal{
		SubjectID:    p.SubjectID,
		Status:       iam.UserActive,
		PlatformRole: iam.PlatformRoleMember,
		WorkspaceIDs: []string{"workspace-a"},
		Memberships:  []iam.Membership{{WorkspaceID: "workspace-a", Role: iam.WorkspaceAdmin}},
	}
	sharedOn := true
	updated, err := s.UpdateGroupSettings(ctx, wsAdmin, GroupSettingsRequest{
		GroupChatID:          groupID,
		SharedSandboxEnabled: &sharedOn,
	})
	if err != nil || !updated.SharedSandboxEnabled || updated.BoundWorkspaceID != "workspace-a" {
		t.Fatalf("UpdateGroupSettings by workspace admin = (%+v, %v)", updated, err)
	}
	ordinaryMember := iam.Principal{
		SubjectID:    "ordinary-user",
		Status:       iam.UserActive,
		PlatformRole: iam.PlatformRoleMember,
		WorkspaceIDs: []string{"workspace-a"},
		Memberships:  []iam.Membership{{WorkspaceID: "workspace-a", Role: iam.WorkspaceMember}},
	}
	sharedOff := false
	if _, err := s.UpdateGroupSettings(ctx, ordinaryMember, GroupSettingsRequest{
		GroupChatID:          groupID,
		SharedSandboxEnabled: &sharedOff,
	}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("ordinary member modified group settings: %v", err)
	}
}

func TestIMGroupWorkspaceAdminReadOnlyAccessAndChatNameUpgrade(t *testing.T) {
	s, _, owner, webGroup := serviceFixture(t)
	ctx := t.Context()

	ch := Channel{
		NamespaceID:     "org:feishu",
		Provider:        "feishu",
		InstallationID:  "autopilot-conn:conn-name-1",
		ExternalGroupID: "oc_admin_view_1",
		ChannelKind:     "managed_agent",
		ConnectionID:    "conn-name-1",
		AgentID:         "agent-1",
	}
	imGroupID, _, err := s.EnsureAgentChannel(ctx, ch, "workspace-a")
	if err != nil {
		t.Fatal(err)
	}
	sysBefore, err := s.GetSystemGroup(ctx, imGroupID)
	if err != nil || sysBefore.Name != "IM 群 oc_admin_view_1" {
		t.Fatalf("unexpected placeholder name: %+v %v", sysBefore, err)
	}

	ch.ChatName = "SkyBot Test"
	if _, _, err := s.EnsureAgentChannel(ctx, ch, "workspace-a"); err != nil {
		t.Fatal(err)
	}
	sysAfter, err := s.GetSystemGroup(ctx, imGroupID)
	if err != nil || sysAfter.Name != "SkyBot Test" {
		t.Fatalf("expected upgraded name SkyBot Test, got %+v %v", sysAfter, err)
	}

	ch.ChatName = "Should Not Overwrite"
	if _, _, err := s.EnsureAgentChannel(ctx, ch, "workspace-a"); err != nil {
		t.Fatal(err)
	}
	sysKeep, err := s.GetSystemGroup(ctx, imGroupID)
	if err != nil || sysKeep.Name != "SkyBot Test" {
		t.Fatalf("custom/real name overwritten: %+v %v", sysKeep, err)
	}

	wsAdmin := iam.Principal{
		SubjectID:    "ws-admin-user",
		Status:       iam.UserActive,
		PlatformRole: iam.PlatformRoleMember,
		WorkspaceIDs: []string{"workspace-a"},
		Memberships:  []iam.Membership{{WorkspaceID: "workspace-a", Role: iam.WorkspaceAdmin}},
	}
	ordinaryMember := iam.Principal{
		SubjectID:    "ws-member-user",
		Status:       iam.UserActive,
		PlatformRole: iam.PlatformRoleMember,
		WorkspaceIDs: []string{"workspace-a"},
		Memberships:  []iam.Membership{{WorkspaceID: "workspace-a", Role: iam.WorkspaceMember}},
	}

	if _, err := s.Get(ctx, wsAdmin, webGroup.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("non-member workspace admin read private web group: %v", err)
	}
	if _, err := s.Get(ctx, ordinaryMember, imGroupID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("ordinary workspace member read IM group without membership: %v", err)
	}

	listed, total, err := s.List(ctx, wsAdmin, 1, 20, "SkyBot")
	if err != nil || total != 1 || len(listed) != 1 || listed[0].ID != imGroupID || listed[0].Membership.Write {
		t.Fatalf("workspace admin list IM group = (%+v, %d, %v)", listed, total, err)
	}
	got, err := s.Get(ctx, wsAdmin, imGroupID)
	if err != nil || got.Name != "SkyBot Test" || !got.Membership.Read || got.Membership.Write {
		t.Fatalf("workspace admin get IM group = (%+v, %v)", got, err)
	}
	if _, err := s.Send(ctx, wsAdmin, SendRequest{GroupChatID: imGroupID, TopicID: got.TopicID, Text: "nope", IdempotencyKey: "k-ro"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("non-member workspace admin bypassed read-only write fence: %v", err)
	}

	if _, err := s.EnsureVerifiedChannel(ctx, wsAdmin, ch, "workspace-a"); err != nil {
		t.Fatal(err)
	}
	joined, err := s.Get(ctx, wsAdmin, imGroupID)
	if err != nil || !joined.Membership.Write {
		t.Fatalf("expected writable membership after EnsureVerifiedChannel: %+v %v", joined, err)
	}
	if _, err := s.SetMember(ctx, wsAdmin, MemberRequest{
		GroupChatID:      imGroupID,
		ExpectedRevision: joined.AudienceRevision,
		Member:           Member{UserID: wsAdmin.SubjectID, WorkspaceID: "workspace-a", Read: false, HistoryFrom: 1},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, wsAdmin, imGroupID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("explicitly revoked workspace admin bypassed revocation: %v", err)
	}
	if _, totalRevoked, err := s.List(ctx, wsAdmin, 1, 20, "SkyBot"); err != nil || totalRevoked != 0 {
		t.Fatalf("revoked workspace admin still sees IM group in list: total=%d err=%v", totalRevoked, err)
	}
	if _, err := s.Get(ctx, owner, webGroup.ID); err != nil {
		t.Fatalf("owner lost access to web group: %v", err)
	}
}
