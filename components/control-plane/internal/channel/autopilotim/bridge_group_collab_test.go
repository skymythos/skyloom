package autopilotim

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

func newGroupCollabTestFixture(t *testing.T) (*Bridge, *autopilot.Service, *bridgeTestOrch, autopilot.IMConnection, *stubAuthNotifier) {
	t.Helper()
	alice := iam.Principal{
		SubjectID:    "user-alice",
		Status:       iam.UserActive,
		PlatformRole: iam.PlatformRoleMember,
		Memberships:  []iam.Membership{{WorkspaceID: "ws-1", Role: iam.WorkspaceMember}},
	}
	orch := newBridgeTestOrch()
	svc := &autopilot.Service{
		Store:    autopilot.NewMemoryStore(),
		Orch:     orch,
		IMCipher: bridgeTestCipher{},
		ResolvePublishedModel: func(context.Context, string, string) (string, managed.ModelSpec, error) {
			return "codex", managed.ModelSpec{ModelID: "m1", Protocol: "openai_responses"}, nil
		},
		ResolveEnvironmentImage: func(context.Context, string, string) (string, string, error) { return "", "", nil },
		GetPublishedAsset: func(context.Context, iam.Principal, string) (assetlibrary.Asset, error) {
			return assetlibrary.Asset{LatestVersion: "1.0.0"}, nil
		},
		GetPublishedMCPPolicy: func(context.Context, string) (assetlibrary.MCPAssetPolicy, error) {
			return assetlibrary.MCPAssetPolicy{Enabled: true}, nil
		},
		ResolveActivePrincipal: func(_ context.Context, id string) (iam.Principal, error) {
			if id == alice.SubjectID {
				return alice, nil
			}
			return iam.Principal{}, iam.ErrAuthenticationFailed
		},
	}
	draft, err := svc.SaveAgent(t.Context(), alice, autopilot.ManagedAgent{
		WorkspaceID:  "ws-1",
		Name:         "财务助手",
		Model:        "gw::m1",
		Instructions: "你是群驻留财务助手",
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	bound, err := svc.BindIMChannel(t.Context(), alice, "ws-1", draft.ID, autopilot.BindIMChannelInput{
		Provider:    "feishu",
		Credentials: map[string]string{"appId": "cli_fin_1", "appSecret": "sec_fin_1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := svc.Store.GetIMConnection(t.Context(), bound.Channels.IMBindings[0].ConnectionID)
	if err != nil {
		t.Fatal(err)
	}
	conn.ExternalBotID = "ou_bot_fin"
	conn.BotName = "财务助手"
	if _, err := svc.Store.UpsertIMConnection(t.Context(), conn); err != nil {
		t.Fatal(err)
	}
	conn, err = svc.Store.GetIMConnection(t.Context(), conn.ID)
	if err != nil {
		t.Fatal(err)
	}
	authCtx := iam.WithPrincipal(t.Context(), alice)
	preview, err := svc.PreviewAgentRelease(authCtx, alice, "ws-1", draft.ID)
	if err != nil || !preview.InteractionAvailable {
		t.Fatalf("preview = %+v, err=%v", preview, err)
	}
	if _, err := svc.PublishAgentRelease(authCtx, alice, "ws-1", draft.ID, autopilot.PublishInput{
		IdempotencyKey:        "pub-group-collab-1",
		PreviewDigest:         preview.PreviewDigest,
		ExpectedDraftRevision: preview.DraftRevision,
	}); err != nil {
		t.Fatal(err)
	}
	notifier := &stubAuthNotifier{baseURL: "https://console.example.com"}
	resolver := stubUnionResolver{
		resolve: func(_ context.Context, _, tenantID, unionID string) (iam.Principal, error) {
			if tenantID == "tenant_home" && unionID == "on_alice" {
				return alice, nil
			}
			return iam.Principal{}, iam.ErrAuthenticationFailed
		},
	}
	b := newBridge(svc, resolver, notifier, time.Minute, nil, 10*time.Millisecond, nil, nil)
	t.Cleanup(b.Close)
	return b, svc, orch, conn, notifier
}

func makeGroupInbound(conn autopilot.IMConnection, eventID, msgID, text string, mentioned bool) imgateway.InboundEvent {
	return imgateway.InboundEvent{
		Provider:              conn.Provider,
		TenantID:              conn.ExternalScope,
		ReceiverTenantKey:     "tenant_home",
		ExternalChatID:        "oc_group_1",
		EventID:               eventID,
		ExternalMessageID:     msgID,
		SenderExternalID:      "ou_alice",
		SenderOpenID:          "ou_alice",
		SenderUnionID:         "on_alice",
		SenderTenantKey:       "tenant_home",
		ChatType:              imgateway.ChatTypeGroup,
		Text:                  text,
		MentionedBot:          mentioned,
		ConnectionID:          conn.ID,
		ManagedAgentID:        conn.AgentID,
		ExternalScope:         conn.ExternalScope,
		ReceiverExternalBotID: conn.ExternalBotID,
		BindingGeneration:     1,
		SenderKind:            imgateway.SenderKindUser,
	}
}

func waitCompletedReply(t *testing.T, sender *cardDeliverySender) imgateway.Reply {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case r := <-sender.ch:
			if r.PlainText || (r.View != nil && r.View.Assistant != nil && !r.Streaming && r.View.Assistant.State == "completed") {
				return r
			}
		case <-deadline:
			t.Fatal("timed out waiting for completed reply")
		}
	}
}

func TestBridgeOrdinaryGroupQuoteReplyAndTopLevelIsolation(t *testing.T) {
	t.Parallel()
	b, svc, orch, conn, _ := newGroupCollabTestFixture(t)
	sender := newCardDeliverySender(b.deliveryStore())

	var mu sync.Mutex
	var claimedEvents []string
	var enrichedSessionIDs []string
	var recordedReplies []string
	b.setHooks(GroupCollaborationHooks{
		ClaimGroupMention: func(_ context.Context, _ autopilot.IMConnection, ev imgateway.InboundEvent) {
			mu.Lock()
			claimedEvents = append(claimedEvents, ev.EventID)
			mu.Unlock()
		},
		EnrichGroupPrompt: func(_ context.Context, _ autopilot.IMConnection, _, sessionID, text string) string {
			mu.Lock()
			enrichedSessionIDs = append(enrichedSessionIDs, sessionID)
			mu.Unlock()
			return "[group-ctx] " + text
		},
		RecordGroupReply: func(_ context.Context, _ autopilot.IMConnection, _, externalMessageID, text string) {
			mu.Lock()
			recordedReplies = append(recordedReplies, externalMessageID+":"+text)
			mu.Unlock()
		},
	})

	ev1 := makeGroupInbound(conn, "ev-1", "om_user_root_1", "@_user_1 汇总本周预算", true)
	ev1.Mentions = []imgateway.Mention{{Key: "@_user_1", ExternalID: "ou_bot_fin", Name: "财务助手", IsBot: true}}
	if err := b.HandleInbound(t.Context(), conn, sender, ev1); err != nil {
		t.Fatal(err)
	}
	reply1 := waitCompletedReply(t, sender)
	botMsgID1 := "om_bot_" + reply1.ID

	routeByRoot, err := svc.Store.GetIMRoute(t.Context(), conn.ID, "oc_group_1", "om_user_root_1")
	if err != nil {
		t.Fatalf("missing root message route: %v", err)
	}
	routeByBotReply, err := svc.Store.GetIMRoute(t.Context(), conn.ID, "oc_group_1", botMsgID1)
	if err != nil || routeByBotReply.SessionID != routeByRoot.SessionID {
		t.Fatalf("bot reply route mismatch: route=%+v err=%v wantSession=%s", routeByBotReply, err, routeByRoot.SessionID)
	}

	ev2 := makeGroupInbound(conn, "ev-2", "om_user_root_2", "@_user_1 另一个独立话题", true)
	ev2.Mentions = []imgateway.Mention{{Key: "@_user_1", ExternalID: "ou_bot_fin", Name: "财务助手", IsBot: true}}
	if err := b.HandleInbound(t.Context(), conn, sender, ev2); err != nil {
		t.Fatal(err)
	}
	_ = waitCompletedReply(t, sender)

	orch.mu.Lock()
	submitsAfterTwoRoots := orch.submits
	turnsBeforeQuote := orch.turns
	orch.mu.Unlock()
	if submitsAfterTwoRoots != 2 || turnsBeforeQuote != 0 {
		t.Fatalf("top-level mentions did not isolate sessions: submits=%d turns=%d", submitsAfterTwoRoots, turnsBeforeQuote)
	}

	evQuote := makeGroupInbound(conn, "ev-3", "om_user_quote_3", "再细分一下研发部门", false)
	evQuote.RootMessageID = "om_user_root_1"
	evQuote.ParentMessageID = botMsgID1
	if err := b.HandleInbound(t.Context(), conn, sender, evQuote); err != nil {
		t.Fatal(err)
	}
	replyQuote := waitCompletedReply(t, sender)
	if !strings.Contains(replyQuote.Text, "[group-ctx] 再细分一下研发部门") {
		t.Fatalf("quote reply did not continue enriched session: got %q", replyQuote.Text)
	}

	orch.mu.Lock()
	finalSubmits, finalTurns := orch.submits, orch.turns
	orch.mu.Unlock()
	if finalSubmits != 2 || finalTurns != 1 {
		t.Fatalf("quote reply should append turn on session 1: submits=%d turns=%d", finalSubmits, finalTurns)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(claimedEvents) != 2 || len(recordedReplies) < 2 {
		t.Fatalf("hooks not invoked as expected: claims=%v recorded=%v", claimedEvents, recordedReplies)
	}
	if len(enrichedSessionIDs) != 3 || enrichedSessionIDs[0] != "" || enrichedSessionIDs[2] != routeByRoot.SessionID {
		t.Fatalf("unexpected enrichedSessionIDs: %v", enrichedSessionIDs)
	}
}

func TestBridgeMentionPreservationAndPureAttachmentSummary(t *testing.T) {
	t.Parallel()
	conn := autopilot.IMConnection{ExternalBotID: "ou_bot_self"}
	ev := imgateway.InboundEvent{
		Text: "@_user_1 请配合 @_user_2 和 @_user_10 核对报表",
		Mentions: []imgateway.Mention{
			{Key: "@_user_1", ExternalID: "ou_bot_self", Name: "主责助手", IsBot: true},
			{Key: "@_user_2", ExternalID: "ou_bot_fin", Name: "财务助手", IsBot: false},
			{Key: "@_user_10", ExternalID: "ou_zhangsan", Name: "张三", IsBot: false},
		},
	}
	got := cleanInboundTextForConn(conn, ev)
	if got != "请配合 @财务助手 和 @张三 核对报表" {
		t.Fatalf("cleanInboundTextForConn() = %q", got)
	}

	b, _, orch, liveConn, _ := newGroupCollabTestFixture(t)
	sender := newCardDeliverySender(b.deliveryStore())
	attachEv := makeGroupInbound(liveConn, "ev-attach", "om_attach_1", "@_user_1", true)
	attachEv.Mentions = []imgateway.Mention{{Key: "@_user_1", ExternalID: "ou_bot_fin", Name: "财务助手", IsBot: true}}
	attachEv.Attachments = []groupcontext.Attachment{{ID: "file_q3_xlsx", Kind: "file", Name: "Q3预算.xlsx"}}
	if err := b.HandleInbound(t.Context(), liveConn, sender, attachEv); err != nil {
		t.Fatal(err)
	}
	_ = waitCompletedReply(t, sender)
	orch.mu.Lock()
	submits := orch.submits
	var prompt string
	if len(orch.lastRun.Nodes) > 0 {
		prompt = orch.lastRun.Nodes[0].Prompt
	}
	orch.mu.Unlock()
	if submits != 1 || !strings.Contains(prompt, "[附件: Q3预算.xlsx(id=file_q3_xlsx,kind=file)]") {
		t.Fatalf("pure attachment should launch session with summary: submits=%d prompt=%q", submits, prompt)
	}
}

func TestBridgeExternalGuestTenantFenceAndProposalCardAction(t *testing.T) {
	t.Parallel()
	b, _, orch, conn, notifier := newGroupCollabTestFixture(t)
	sender := newCardDeliverySender(b.deliveryStore())

	guestEv := makeGroupInbound(conn, "ev-guest", "om_guest_1", "@_user_1 你好", true)
	guestEv.ReceiverTenantKey = "tenant_home"
	guestEv.SenderTenantKey = "tenant_external_partner"
	guestEv.SenderUnionID = "on_external_guest"
	if err := b.HandleInbound(t.Context(), conn, sender, guestEv); err != nil {
		t.Fatal(err)
	}
	reply := waitCompletedReply(t, sender)
	if !strings.Contains(reply.Text, "仅面向本企业工作区成员开放") {
		t.Fatalf("unexpected guest reply: %q", reply.Text)
	}
	notifier.mu.Lock()
	dmCount := len(notifier.calls)
	notifier.mu.Unlock()
	orch.mu.Lock()
	submits := orch.submits
	orch.mu.Unlock()
	if dmCount != 0 || submits != 0 {
		t.Fatalf("external guest leaked auth DM or started session: dmCount=%d submits=%d", dmCount, submits)
	}

	var capturedProposal imgateway.RoleCardActionEvent
	var proposalCalls int
	b.setHooks(GroupCollaborationHooks{
		HandleProposalCard: func(_ context.Context, _ autopilot.IMConnection, _ imgateway.ReplySender, ev imgateway.RoleCardActionEvent) error {
			proposalCalls++
			capturedProposal = ev
			return nil
		},
	})
	cardEv := imgateway.RoleCardActionEvent{
		Role:              expectedRoleIngress(conn),
		Provider:          conn.Provider,
		TenantID:          conn.ExternalScope,
		EventID:           "card-prop-1",
		ExternalChatID:    "oc_group_1",
		ExternalMessageID: "om_prop_card_1",
		SenderExternalID:  "ou_admin",
		SenderOpenID:      "ou_admin",
		SenderUnionID:     "on_admin_union",
		SenderTenantKey:   "tenant_home",
		Action: imgateway.CardAction{
			Action:    "group_schedule_confirm",
			RequestID: "prop-123",
		},
	}
	if err := b.HandleRoleCardAction(t.Context(), conn, sender, cardEv); err != nil {
		t.Fatalf("HandleRoleCardAction proposal failed: %v", err)
	}
	if err := b.HandleRoleCardAction(t.Context(), conn, sender, cardEv); err != nil {
		t.Fatalf("HandleRoleCardAction duplicate failed: %v", err)
	}
	if proposalCalls != 1 || capturedProposal.SenderUnionID != "on_admin_union" || capturedProposal.Action.RequestID != "prop-123" {
		t.Fatalf("unexpected proposal card dispatch: calls=%d ev=%+v", proposalCalls, capturedProposal)
	}
}

type stubProactiveAdapter struct {
	cfg imgateway.AdapterConfig
}

func (a *stubProactiveAdapter) Start(ctx context.Context) error {
	<-ctx.Done()
	return nil
}
func (a *stubProactiveAdapter) Stop(context.Context) error                         { return nil }
func (a *stubProactiveAdapter) SendOutbox(context.Context, imgateway.Outbox) error { return nil }
func (a *stubProactiveAdapter) SendBotReply(ctx context.Context, reply imgateway.Reply) error {
	reply.ExternalMessageID = "om_proactive_99"
	if a.cfg.BotReplies != nil {
		return a.cfg.BotReplies.SaveReplyDelivery(ctx, reply, json.RawMessage(`{"messageId":"om_proactive_99"}`))
	}
	return nil
}

func TestSupervisorProactiveReplyAndLifecycleHooks(t *testing.T) {
	t.Parallel()
	_, svc, _, conn, notifier := newGroupCollabTestFixture(t)
	var cfgMu sync.Mutex
	var lastCfg imgateway.AdapterConfig
	reg, err := imgateway.NewRegistry(
		imgateway.Provider{
			ID: "feishu",
			Open: func(cfg imgateway.AdapterConfig) (imgateway.Adapter, error) {
				cfgMu.Lock()
				lastCfg = cfg
				cfgMu.Unlock()
				return &stubProactiveAdapter{cfg: cfg}, nil
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	var hookMu sync.Mutex
	var observed, botRemoved, recalled int
	sup, err := NewSupervisor(Config{
		Service:      svc,
		Registry:     reg,
		AuthNotifier: notifier,
		CollaborationHooks: GroupCollaborationHooks{
			ObserveGroupInbound: func(context.Context, autopilot.IMConnection, imgateway.InboundEvent) error {
				hookMu.Lock()
				observed++
				hookMu.Unlock()
				return nil
			},
			OnGroupLifecycle: func(_ context.Context, _ autopilot.IMConnection, ev imgateway.GroupLifecycleEvent) error {
				if ev.Kind == imgateway.GroupLifecycleBotRemoved {
					hookMu.Lock()
					botRemoved++
					hookMu.Unlock()
				}
				return nil
			},
			OnMessageLifecycle: func(_ context.Context, _ autopilot.IMConnection, ev imgateway.MessageLifecycleEvent) error {
				if ev.Kind == imgateway.MessageLifecycleRecalled {
					hookMu.Lock()
					recalled++
					hookMu.Unlock()
				}
				return nil
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if err := sup.ReconcileOnce(ctx); err != nil {
		t.Fatal(err)
	}
	defer sup.shutdownAll(t.Context())

	msgID, err := sup.SendProactiveReply(ctx, conn.ID, imgateway.Reply{
		ChatID:   "oc_group_1",
		ChatType: imgateway.ChatTypeGroup,
		Text:     "定时日报",
	})
	if err != nil || msgID != "om_proactive_99" {
		t.Fatalf("SendProactiveReply() = (%q, %v), want om_proactive_99", msgID, err)
	}
	cfgMu.Lock()
	activeCfg := lastCfg
	cfgMu.Unlock()
	if _, _, err := activeCfg.InboundHook(ctx, imgateway.InboundEvent{ChatType: imgateway.ChatTypeGroup, ExternalChatID: "oc_group_1"}); err != nil {
		t.Fatal(err)
	}
	if err := activeCfg.GroupLifecycle(ctx, imgateway.GroupLifecycleEvent{Kind: imgateway.GroupLifecycleBotRemoved, ExternalChatID: "oc_group_1"}); err != nil {
		t.Fatal(err)
	}
	if err := activeCfg.MessageLifecycle(ctx, imgateway.MessageLifecycleEvent{Kind: imgateway.MessageLifecycleRecalled, ExternalChatID: "oc_group_1", ExternalMessageID: "om_1"}); err != nil {
		t.Fatal(err)
	}
	hookMu.Lock()
	defer hookMu.Unlock()
	if observed != 1 || botRemoved != 1 || recalled != 1 {
		t.Fatalf("lifecycle hooks counts = (%d, %d, %d), want (1, 1, 1)", observed, botRemoved, recalled)
	}
}
