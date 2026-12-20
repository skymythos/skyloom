package autopilotim

import (
	"context"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

type bridgePolicyIdentityStub struct {
	byUnion map[string]iam.Principal
}

func (s bridgePolicyIdentityStub) ResolvePrincipalByUnionID(_ context.Context, _, _, unionID string) (iam.Principal, error) {
	p, ok := s.byUnion[unionID]
	if !ok {
		return iam.Principal{}, iam.ErrAuthenticationFailed
	}
	return p, nil
}

func orchSnapshot(o *bridgeTestOrch) (int, string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	prompt := ""
	if len(o.lastRun.Nodes) > 0 {
		prompt = o.lastRun.Nodes[0].Prompt
	}
	return o.submits, prompt
}

func TestBridgeOpenAccessContextNoneAndPreferMemberSessionIsolation(t *testing.T) {
	bridge, svc, orch, conn, notifier := newGroupCollabTestFixture(t)
	defer bridge.Close()
	bridge.identityResolver = bridgePolicyIdentityStub{
		byUnion: map[string]iam.Principal{
			"u_alice": {
				SubjectID:    "user-alice",
				Status:       iam.UserActive,
				PlatformRole: iam.PlatformRoleMember,
				Memberships:  []iam.Membership{{WorkspaceID: "ws-1", Role: iam.WorkspaceMember}},
			},
			"u_bob": {
				SubjectID:    "user-bob",
				Status:       iam.UserActive,
				PlatformRole: iam.PlatformRoleMember,
				Memberships:  []iam.Membership{{WorkspaceID: "ws-1", Role: iam.WorkspaceMember}},
			},
		},
	}

	var mode string
	var enrichedCalls int
	bridge.setHooks(GroupCollaborationHooks{
		EvaluateGroupInbound: func(_ context.Context, _ autopilot.IMConnection, ev imgateway.InboundEvent, _ bool) (GroupInboundPolicyDecision, bool) {
			switch mode {
			case "open_none":
				return GroupInboundPolicyDecision{
					GroupID: "g-1", Accept: true, ReplyMode: "all_messages",
					ContextMode: "none", AccessMode: "open", CostAttribution: "bot_only",
				}, true
			case "auth_only":
				return GroupInboundPolicyDecision{
					GroupID: "g-1", Accept: ev.MentionedBot, ReplyMode: "mention_only",
					ContextMode: "current_thread", AccessMode: "authenticated", CostAttribution: "prefer_member",
				}, true
			case "prefer_member_recent":
				return GroupInboundPolicyDecision{
					GroupID: "g-1", Accept: true, ReplyMode: "all_messages",
					ContextMode: "thread_and_recent_group", AccessMode: "authenticated", CostAttribution: "prefer_member",
				}, true
			default:
				return GroupInboundPolicyDecision{Accept: ev.MentionedBot}, true
			}
		},
		EnrichGroupPrompt: func(_ context.Context, _ autopilot.IMConnection, _, _, text string) string {
			enrichedCalls++
			return "[RECENT]\n" + text
		},
	})

	sender := newCardDeliverySender(bridge.deliveryStore())

	// 1. 开放模式 + context=none：未绑号同租户成员免 @ 直接对话，且不保存 IMRoute、不拼接群历史
	mode = "open_none"
	evOpen := imgateway.InboundEvent{
		Provider: "feishu", TenantID: conn.ExternalScope, ExternalChatID: "oc_open",
		EventID: "ev_open_1", ExternalMessageID: "om_open_1", SenderExternalID: "ou_guest",
		SenderUnionID: "u_unlinked", SenderTenantKey: conn.ExternalScope, ReceiverTenantKey: conn.ExternalScope,
		SenderKind: imgateway.SenderKindUser, ChatType: imgateway.ChatTypeGroup, Text: "开放群提问",
		ConnectionID: conn.ID, ManagedAgentID: conn.AgentID, ExternalScope: conn.ExternalScope, ReceiverExternalBotID: conn.ExternalBotID, BindingGeneration: 1,
	}
	if err := bridge.HandleInbound(t.Context(), conn, sender, evOpen); err != nil {
		t.Fatalf("open mode inbound failed: %v", err)
	}
	if enrichedCalls != 0 {
		t.Fatalf("context_mode=none must skip EnrichGroupPrompt, got %d calls", enrichedCalls)
	}
	if _, err := svc.Store.GetIMRoute(t.Context(), conn.ID, "oc_open", "om_open_1"); err == nil {
		t.Fatal("context_mode=none must not persist IMRoute")
	}

	// 跨租户外部访客即使在开放模式也必须拒绝
	evExternal := evOpen
	evExternal.EventID = "ev_ext_1"
	evExternal.SenderTenantKey = "other_tenant"
	beforeCount, _ := orchSnapshot(orch)
	if err := bridge.HandleInbound(t.Context(), conn, sender, evExternal); err != nil {
		t.Fatal(err)
	}
	afterExtCount, _ := orchSnapshot(orch)
	if afterExtCount != beforeCount {
		t.Fatal("external guest tenant must be rejected even in open mode")
	}

	// 2. 鉴权模式：未绑号成员私聊发送绑定入口
	mode = "auth_only"
	evAuth := evOpen
	evAuth.EventID = "ev_auth_1"
	evAuth.MentionedBot = true
	if err := bridge.HandleInbound(t.Context(), conn, sender, evAuth); err != nil {
		t.Fatal(err)
	}
	notifier.mu.Lock()
	dmCalls := len(notifier.calls)
	notifier.mu.Unlock()
	if dmCalls == 0 {
		t.Fatal("authenticated mode must trigger DM auth link for unlinked caller")
	}

	// 3. prefer_member 模式下切换发言人必须新建 Session，禁止串用上一位成员 Session
	mode = "prefer_member_recent"
	evAlice := evOpen
	evAlice.ExternalChatID = "oc_pm"
	evAlice.EventID = "ev_alice_1"
	evAlice.ExternalMessageID = "om_alice_1"
	evAlice.SenderUnionID = "u_alice"
	evAlice.Text = "alice question"
	if err := bridge.HandleInbound(t.Context(), conn, sender, evAlice); err != nil {
		t.Fatal(err)
	}
	sessionsAfterAlice, _ := orchSnapshot(orch)
	evBob := evAlice
	evBob.EventID = "ev_bob_1"
	evBob.ExternalMessageID = "om_bob_1"
	evBob.ParentMessageID = "om_alice_1"
	evBob.SenderUnionID = "u_bob"
	evBob.Text = "bob follow up"
	if err := bridge.HandleInbound(t.Context(), conn, sender, evBob); err != nil {
		t.Fatal(err)
	}
	sessionsAfterBob, lastPrompt := orchSnapshot(orch)
	if sessionsAfterBob != sessionsAfterAlice+1 {
		t.Fatalf("prefer_member must start new session when caller changes, got %d vs %d", sessionsAfterBob, sessionsAfterAlice+1)
	}
	if enrichedCalls == 0 || !strings.Contains(lastPrompt, "[RECENT]") {
		t.Fatal("thread_and_recent_group must inject recent group context")
	}
}
