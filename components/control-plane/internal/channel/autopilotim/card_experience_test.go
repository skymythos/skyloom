package autopilotim

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	acp "github.com/coder/acp-go-sdk"
)

type asyncCardTestOrch struct {
	mu          sync.Mutex
	runs        map[string]managed.RunRecord
	live        *managed.LiveHub
	submitHook  func(spec managed.RunSpec, rec *managed.RunRecord)
	turnHook    func(runID, input string, rec *managed.RunRecord)
	resolveHook func(runID string, dec managed.ToolApprovalDecision, rec *managed.RunRecord)
}

func newAsyncCardTestOrch() *asyncCardTestOrch {
	return &asyncCardTestOrch{
		runs: make(map[string]managed.RunRecord),
		live: managed.NewLiveHub(64),
	}
}

func (o *asyncCardTestOrch) SubmitSession(_ context.Context, spec managed.RunSpec) (managed.RunRecord, error) {
	o.mu.Lock()
	rec := managed.RunRecord{
		WorkspaceID: spec.WorkspaceID,
		RunID:       spec.RunID,
		State:       managed.StateRunning,
		Result:      managed.RunResult{Nodes: map[string]managed.NodeResult{"agent": {}}},
		UpdatedAt:   time.Now().UTC(),
	}
	if o.submitHook != nil {
		o.submitHook(spec, &rec)
	}
	o.runs[spec.WorkspaceID+":"+spec.RunID] = rec
	o.mu.Unlock()
	return rec, nil
}

func cloneTestRun(rec managed.RunRecord) managed.RunRecord {
	if rec.Result.Nodes != nil {
		nodes := make(map[string]managed.NodeResult, len(rec.Result.Nodes))
		maps.Copy(nodes, rec.Result.Nodes)
		rec.Result.Nodes = nodes
	}
	if rec.PendingApproval != nil {
		cp := *rec.PendingApproval
		rec.PendingApproval = &cp
	}
	return rec
}

func (o *asyncCardTestOrch) GetRun(_ context.Context, ws, runID string) (managed.RunRecord, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	rec, ok := o.runs[ws+":"+runID]
	if !ok {
		return managed.RunRecord{}, managed.ErrRunNotFound
	}
	return cloneTestRun(rec), nil
}

func (o *asyncCardTestOrch) AppendSessionTurn(_ context.Context, ws, runID, input string) (managed.RunRecord, error) {
	o.mu.Lock()
	rec := cloneTestRun(o.runs[ws+":"+runID])
	rec.State = managed.StateRunning
	rec.WaitKind = managed.WaitKindNone
	rec.PendingApproval = nil
	rec.WaitRevision++
	rec.UpdatedAt = time.Now().UTC()
	if o.turnHook != nil {
		o.turnHook(runID, input, &rec)
	}
	o.runs[ws+":"+runID] = rec
	o.mu.Unlock()
	return cloneTestRun(rec), nil
}

func (o *asyncCardTestOrch) ResolveToolApproval(_ context.Context, ws, runID, approvalID string, expectedWaitRev uint64, dec managed.ToolApprovalDecision) (managed.RunRecord, bool, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	rec := cloneTestRun(o.runs[ws+":"+runID])
	if rec.State != managed.StateWaiting || rec.WaitKind != managed.WaitKindApproval || rec.WaitRevision != expectedWaitRev || rec.PendingApproval == nil || rec.PendingApproval.ApprovalID != approvalID {
		return cloneTestRun(rec), false, managed.ErrApprovalConflict
	}
	rec.State = managed.StateRunning
	rec.WaitKind = managed.WaitKindNone
	rec.PendingApproval = nil
	rec.WaitRevision++
	rec.UpdatedAt = time.Now().UTC()
	if o.resolveHook != nil {
		o.resolveHook(runID, dec, &rec)
	}
	o.runs[ws+":"+runID] = rec
	return cloneTestRun(rec), true, nil
}

func (o *asyncCardTestOrch) CancelRun(_ context.Context, ws, runID, _ string) (managed.RunRecord, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	rec := cloneTestRun(o.runs[ws+":"+runID])
	rec.State = managed.StateCanceled
	o.runs[ws+":"+runID] = rec
	return cloneTestRun(rec), nil
}

func (o *asyncCardTestOrch) Live() *managed.LiveHub { return o.live }

func (o *asyncCardTestOrch) updateRun(ws, runID string, fn func(*managed.RunRecord)) {
	o.mu.Lock()
	rec := cloneTestRun(o.runs[ws+":"+runID])
	fn(&rec)
	rec.UpdatedAt = time.Now().UTC()
	o.runs[ws+":"+runID] = rec
	o.mu.Unlock()
}

type cardDeliverySender struct {
	store   imgateway.ReplyDeliveryStore
	mu      sync.Mutex
	replies []imgateway.Reply
	ch      chan imgateway.Reply
	errFn   func(imgateway.Reply) error
}

func newCardDeliverySender(store imgateway.ReplyDeliveryStore) *cardDeliverySender {
	return &cardDeliverySender{store: store, ch: make(chan imgateway.Reply, 32)}
}

func (s *cardDeliverySender) SendBotReply(ctx context.Context, reply imgateway.Reply) error {
	s.mu.Lock()
	errFn := s.errFn
	s.mu.Unlock()
	if errFn != nil {
		if err := errFn(reply); err != nil {
			return err
		}
	}
	if !reply.PlainText && s.store != nil {
		state := struct {
			CardID   string `json:"cardId"`
			Version  uint64 `json:"version"`
			Sequence int    `json:"sequence"`
		}{CardID: "card_" + reply.ID, Sequence: 1}
		if reply.View != nil && reply.View.Assistant != nil {
			state.Version = reply.View.Assistant.Version
		}
		raw, _ := json.Marshal(state)
		updated := reply
		if updated.ExternalMessageID == "" {
			updated.ExternalMessageID = "om_bot_" + reply.ID
		}
		if err := s.store.SaveReplyDelivery(ctx, updated, raw); err != nil {
			return err
		}
	}
	s.mu.Lock()
	s.replies = append(s.replies, reply)
	s.mu.Unlock()
	select {
	case s.ch <- reply:
	default:
	}
	return nil
}

func publishACPLiveFrame(hub *managed.LiveHub, ws, runID string, seq uint64, note acp.SessionNotification) {
	params, _ := json.Marshal(note)
	rpc, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": json.RawMessage(params)})
	payload, _ := json.Marshal(map[string]any{"line": string(rpc), "shimFrameId": seq})
	hub.Publish(managed.LiveEvent{
		WorkspaceID: ws,
		RunID:       runID,
		NodeID:      "agent",
		Attempt:     1,
		Seq:         seq,
		Stream:      "stdout",
		Kind:        "acp.frame",
		Payload:     payload,
		Timestamp:   time.Now().UTC(),
	})
}

func setupCardTestEnv(t *testing.T, orch *asyncCardTestOrch) (*autopilot.Service, autopilot.IMConnection, iam.Principal, *Bridge, *cardDeliverySender) {
	t.Helper()
	alice := iam.Principal{
		SubjectID:    "u-alice",
		Status:       iam.UserActive,
		PlatformRole: iam.PlatformRoleMember,
		Memberships:  []iam.Membership{{WorkspaceID: "ws-1", Role: iam.WorkspaceAdmin}},
	}
	svc := &autopilot.Service{
		Store:    autopilot.NewMemoryStore(),
		Orch:     orch,
		IMCipher: bridgeTestCipher{},
	}
	agent, err := svc.SaveAgent(t.Context(), alice, autopilot.ManagedAgent{
		WorkspaceID: "ws-1", Name: "Sky Developer", Model: "gw::claude-sonnet", SourceMode: autopilot.SourceModeDirect,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	bound, err := svc.BindIMChannel(t.Context(), alice, "ws-1", agent.ID, autopilot.BindIMChannelInput{
		Provider:    "feishu",
		Credentials: map[string]string{"appId": "cli_sky_1", "appSecret": "sec_1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PublishAgent(t.Context(), alice, "ws-1", agent.ID); err != nil {
		t.Fatal(err)
	}
	conn, err := svc.Store.GetIMConnection(t.Context(), bound.Channels.IMBindings[0].ConnectionID)
	if err != nil {
		t.Fatal(err)
	}
	resolver := stubUnionResolver{resolve: func(_ context.Context, _, tenantID, unionID string) (iam.Principal, error) {
		if tenantID == "tenant-1" && unionID == "on_alice" {
			return alice, nil
		}
		return iam.Principal{}, iam.ErrAuthenticationFailed
	}}
	b := newBridge(svc, resolver, nil, 0, nil, 15*time.Millisecond, nil, nil)
	t.Cleanup(b.Close)
	sender := newCardDeliverySender(b.deliveryStore())
	return svc, conn, alice, b, sender
}

func makeLarkInboundEvent(conn autopilot.IMConnection, eventID, text string) imgateway.InboundEvent {
	return imgateway.InboundEvent{
		Provider:              "feishu",
		TenantID:              conn.ExternalScope,
		ExternalChatID:        "oc_chat_1",
		EventID:               eventID,
		ExternalMessageID:     "om_" + eventID,
		ExternalThreadID:      "om_thread_1",
		ReplyInThread:         true,
		SenderExternalID:      "ou_alice",
		SenderUnionID:         "on_alice",
		SenderTenantKey:       "tenant-1",
		ChatType:              imgateway.ChatTypeGroup,
		MentionedBot:          true,
		Text:                  text,
		ConnectionID:          conn.ID,
		ManagedAgentID:        conn.AgentID,
		ExternalScope:         conn.ExternalScope,
		ReceiverExternalBotID: conn.ExternalBotID,
		BindingGeneration:     1,
		SenderKind:            imgateway.SenderKindUser,
	}
}

func waitMatchingReply(t *testing.T, ch <-chan imgateway.Reply, pred func(imgateway.Reply) bool) imgateway.Reply {
	t.Helper()
	deadline := time.After(4 * time.Second)
	for {
		select {
		case r := <-ch:
			if pred(r) {
				return r
			}
		case <-deadline:
			t.Fatal("timed out waiting for matching card reply")
			return imgateway.Reply{}
		}
	}
}

func TestLarkStreamingCardSplitsPreToolNarrationAndRendersInsights(t *testing.T) {
	t.Parallel()
	orch := newAsyncCardTestOrch()
	runIDCh := make(chan string, 1)
	orch.submitHook = func(spec managed.RunSpec, _ *managed.RunRecord) {
		runIDCh <- spec.RunID
	}
	_, conn, _, b, sender := setupCardTestEnv(t, orch)

	if err := b.HandleInbound(t.Context(), conn, sender, makeLarkInboundEvent(conn, "ev-stream-1", "查一下企业知识库")); err != nil {
		t.Fatal(err)
	}
	runID := <-runIDCh

	// Wait for initial streaming card.
	first := waitMatchingReply(t, sender.ch, func(r imgateway.Reply) bool {
		return !r.PlainText && r.Streaming && r.View != nil && r.View.Assistant != nil
	})
	if first.View.Assistant.State != "running" || first.Text != "正在思考…" {
		t.Fatalf("initial card = %+v, text=%q", first.View.Assistant, first.Text)
	}

	// Emit thinking, pre-tool narration, tool call start/complete, usage, and final answer.
	publishACPLiveFrame(orch.live, "ws-1", runID, 1, acp.SessionNotification{SessionId: "s1", Update: acp.UpdateAgentThoughtText("分析：应先查询工作区知识库。")})
	publishACPLiveFrame(orch.live, "ws-1", runID, 2, acp.SessionNotification{SessionId: "s1", Update: acp.UpdateAgentMessageText("我先检查 CLI 工具是否可用。")})
	publishACPLiveFrame(orch.live, "ws-1", runID, 3, acp.SessionNotification{SessionId: "s1", Update: acp.StartToolCall(acp.ToolCallId("tc-1"), "skymythos kb list", acp.WithStartKind(acp.ToolKindFetch))})

	// Activity change should trigger immediate streaming update with tool call activity.
	streamTool := waitMatchingReply(t, sender.ch, func(r imgateway.Reply) bool {
		return r.Streaming && r.View != nil && r.View.Assistant != nil && r.View.Assistant.Insights != nil && len(r.View.Assistant.Insights.Activities) == 1
	})
	if streamTool.View.Assistant.Insights.Activities[0].Name != "skymythos kb list" || streamTool.View.Assistant.Insights.Activities[0].State != "started" {
		t.Fatalf("stream activity = %+v", streamTool.View.Assistant.Insights.Activities)
	}

	publishACPLiveFrame(orch.live, "ws-1", runID, 4, acp.SessionNotification{SessionId: "s1", Update: acp.UpdateToolCall(acp.ToolCallId("tc-1"), acp.WithUpdateStatus(acp.ToolCallStatusCompleted))})
	publishACPLiveFrame(orch.live, "ws-1", runID, 5, acp.SessionNotification{
		SessionId: "s1",
		Update: acp.SessionUpdate{UsageUpdate: &acp.SessionUsageUpdate{
			SessionUpdate: "usage_update",
			Used:          1200,
			Size:          200000,
			Cost:          &acp.Cost{Amount: 0.0042, Currency: "USD"},
		}},
	})
	publishACPLiveFrame(orch.live, "ws-1", runID, 6, acp.SessionNotification{SessionId: "s1", Update: acp.UpdateAgentMessageText("| 知识库 | 文档数 |\n|---|---|\n| E2E KB | 2 |")})

	orch.updateRun("ws-1", runID, func(rec *managed.RunRecord) {
		rec.State = managed.StateWaiting
		rec.WaitKind = managed.WaitKindIdleWarm
		rec.WaitRevision = 1
		rec.CursorSeq = 6
		rec.ActiveElapsedMs = 2450
		rec.Result.TurnCount = 1
		rec.Result.Nodes["agent"] = managed.NodeResult{
			OutputText: "我先检查 CLI 工具是否可用。\n\n| 知识库 | 文档数 |\n|---|---|\n| E2E KB | 2 |",
			Usage:      managed.ModelUsage{InputTokens: 900, OutputTokens: 300, CacheReadTokens: 200},
		}
	})
	orch.live.Publish(managed.LiveEvent{WorkspaceID: "ws-1", RunID: runID, Seq: 7, Kind: "run.terminal"})

	final := waitMatchingReply(t, sender.ch, func(r imgateway.Reply) bool {
		return !r.Streaming && r.View != nil && r.View.Assistant != nil && r.View.Assistant.State == "completed"
	})
	if !final.AnswerActions || final.ID != first.ID {
		t.Fatalf("final card AnswerActions=%v ID=%q first=%q", final.AnswerActions, final.ID, first.ID)
	}
	if !strings.HasPrefix(final.Text, "| 知识库 | 文档数 |") || strings.Contains(final.Text, "我先检查 CLI") {
		t.Fatalf("expected pre-tool narration moved out of main answer, got %q", final.Text)
	}
	ins := final.View.Assistant.Insights
	if ins == nil || !strings.Contains(ins.ThinkingSummary, "我先检查 CLI") || !strings.Contains(ins.ThinkingSummary, "分析：应先查询工作区知识库") {
		t.Fatalf("insights thinking = %+v", ins)
	}
	if ins.Model != "gw::claude-sonnet" || ins.ElapsedMillis == nil || *ins.ElapsedMillis != 2450 {
		t.Fatalf("insights elapsed/model = %+v", ins)
	}
	if ins.Tokens == nil || *ins.Tokens.Input != 900 || *ins.Tokens.Output != 300 || *ins.Tokens.CacheRead != 200 {
		t.Fatalf("insights tokens = %+v", ins.Tokens)
	}
	if ins.Context == nil || *ins.Context.UsedTokens != 1200 || *ins.Context.CapacityTokens != 200000 {
		t.Fatalf("insights context = %+v", ins.Context)
	}
	if ins.Cost == nil || ins.Cost.TotalUSD != 0.0042 {
		t.Fatalf("insights cost = %+v", ins.Cost)
	}
	if len(ins.Activities) != 1 || ins.Activities[0].State != "completed" {
		t.Fatalf("insights activities = %+v", ins.Activities)
	}
}

func TestLarkApprovalCardCallbacksAndFollowupRegenerate(t *testing.T) {
	t.Parallel()
	orch := newAsyncCardTestOrch()
	runIDCh := make(chan string, 2)
	orch.submitHook = func(spec managed.RunSpec, rec *managed.RunRecord) {
		rec.State = managed.StateWaiting
		rec.WaitKind = managed.WaitKindApproval
		rec.WaitRevision = 1
		rec.PendingApproval = &managed.ToolApprovalRequest{
			ApprovalID:    "apr-1",
			ToolName:      "github:merge_pr",
			ArgumentsJSON: `{"pr":42}`,
		}
		runIDCh <- spec.RunID
	}
	orch.resolveHook = func(_ string, dec managed.ToolApprovalDecision, rec *managed.RunRecord) {
		rec.State = managed.StateWaiting
		rec.WaitKind = managed.WaitKindIdleWarm
		rec.Result.TurnCount = 1
		rec.Result.Nodes["agent"] = managed.NodeResult{
			OutputText: fmt.Sprintf("审批结果：%v", dec.Approved),
			Usage:      managed.ModelUsage{InputTokens: 150, OutputTokens: 50},
		}
	}
	orch.turnHook = func(_ string, input string, rec *managed.RunRecord) {
		rec.State = managed.StateWaiting
		rec.WaitKind = managed.WaitKindIdleWarm
		rec.Result.TurnCount++
		rec.Result.Nodes["agent"] = managed.NodeResult{
			OutputText: "新回复：" + input,
			Usage:      managed.ModelUsage{InputTokens: 250, OutputTokens: 90},
		}
	}
	svc, conn, alice, b, sender := setupCardTestEnv(t, orch)

	if err := b.HandleInbound(t.Context(), conn, sender, makeLarkInboundEvent(conn, "ev-apr-init", "请合并 PR 42")); err != nil {
		t.Fatal(err)
	}
	<-runIDCh

	aprCard := waitMatchingReply(t, sender.ch, func(r imgateway.Reply) bool {
		return r.View != nil && r.View.Assistant != nil && r.View.Assistant.State == "confirmation_required"
	})
	if aprCard.View.Assistant.Confirmation == nil || aprCard.View.Assistant.Confirmation.ID != "apr-1" || !strings.Contains(aprCard.View.Assistant.Confirmation.Summary, "github:merge_pr") {
		t.Fatalf("approval card confirmation = %+v", aprCard.View.Assistant.Confirmation)
	}

	role := expectedRoleIngress(conn)
	cardMessageID := "om_bot_" + aprCard.ID
	baseAction := imgateway.RoleCardActionEvent{
		Role:              role,
		Provider:          "feishu",
		TenantID:          conn.ExternalScope,
		ExternalChatID:    "oc_chat_1",
		ExternalMessageID: cardMessageID,
		SenderExternalID:  "ou_alice",
		SenderTenantKey:   "tenant-1",
		EventID:           "cb-1",
		Action: imgateway.CardAction{
			Action:  "assistant_confirm",
			ReplyID: aprCard.ID,
			Control: &imgateway.ControlAction{Revision: aprCard.View.Assistant.Version, Value: "apr-1"},
		},
	}

	// Non-origin user cannot click buttons.
	otherUser := baseAction
	otherUser.EventID = "cb-other"
	otherUser.SenderExternalID = "ou_bob"
	var rej *imgateway.ActionRejection
	if err := b.HandleRoleCardAction(t.Context(), conn, sender, otherUser); !errors.As(err, &rej) {
		t.Fatalf("expected ActionRejection for non-origin operator, got %v", err)
	}

	// Stale revision is rejected.
	stale := baseAction
	stale.EventID = "cb-stale"
	stale.Action.Control = &imgateway.ControlAction{Revision: 99, Value: "apr-1"}
	if err := b.HandleRoleCardAction(t.Context(), conn, sender, stale); !errors.Is(err, imgateway.ErrConflict) {
		t.Fatalf("expected ErrConflict for stale revision, got %v", err)
	}

	// Origin user confirms -> resumes in place on the SAME ReplyID and Delivery!
	if err := b.HandleRoleCardAction(t.Context(), conn, sender, baseAction); err != nil {
		t.Fatalf("confirm action failed: %v", err)
	}
	resumedCard := waitMatchingReply(t, sender.ch, func(r imgateway.Reply) bool {
		return r.ID == aprCard.ID && r.View != nil && r.View.Assistant != nil && r.View.Assistant.State == "completed"
	})
	if resumedCard.Text != "审批结果：true" || len(resumedCard.Delivery) == 0 || !resumedCard.AnswerActions {
		t.Fatalf("resumed card = %+v", resumedCard)
	}

	// Duplicate EventID is idempotently ignored.
	if err := b.HandleRoleCardAction(t.Context(), conn, sender, baseAction); err != nil {
		t.Fatalf("duplicate callback err=%v", err)
	}

	// Followup action triggers a new turn on the existing session.
	followupAction := imgateway.RoleCardActionEvent{
		Role:              role,
		Provider:          "feishu",
		TenantID:          conn.ExternalScope,
		ExternalChatID:    "oc_chat_1",
		ExternalMessageID: resumedCard.ExternalMessageID,
		SenderExternalID:  "ou_alice",
		SenderTenantKey:   "tenant-1",
		EventID:           "cb-followup",
		Action:            imgateway.CardAction{Action: "reply_followup", ReplyID: resumedCard.ID, Answer: "顺便检查测试"},
	}
	if err := b.HandleRoleCardAction(t.Context(), conn, sender, followupAction); err != nil {
		t.Fatalf("followup action failed: %v", err)
	}
	followupCard := waitMatchingReply(t, sender.ch, func(r imgateway.Reply) bool {
		return r.ID != resumedCard.ID && r.View != nil && r.View.Assistant != nil && r.View.Assistant.State == "completed"
	})
	if followupCard.Text != "新回复：顺便检查测试" {
		t.Fatalf("followup text = %q", followupCard.Text)
	}
	// Delta tokens on turn 2: 250-150 = 100 input, 90-50 = 40 output.
	if followupCard.View.Assistant.Insights == nil || followupCard.View.Assistant.Insights.Tokens == nil || *followupCard.View.Assistant.Insights.Tokens.Input != 100 || *followupCard.View.Assistant.Insights.Tokens.Output != 40 {
		t.Fatalf("expected delta tokens (100/40), got %+v", followupCard.View.Assistant.Insights)
	}

	// Regenerate action replays PromptText of the card ("请合并 PR 42" from aprCard).
	regenAction := followupAction
	regenAction.EventID = "cb-regen"
	regenAction.ExternalMessageID = resumedCard.ExternalMessageID
	regenAction.Action = imgateway.CardAction{Action: "reply_regenerate", ReplyID: resumedCard.ID}
	if err := b.HandleRoleCardAction(t.Context(), conn, sender, regenAction); err != nil {
		t.Fatalf("regenerate action failed: %v", err)
	}
	regenCard := waitMatchingReply(t, sender.ch, func(r imgateway.Reply) bool {
		return r.ID != resumedCard.ID && r.ID != followupCard.ID && r.View != nil && r.View.Assistant != nil && r.View.Assistant.State == "completed"
	})
	if regenCard.Text != "新回复：请合并 PR 42" {
		t.Fatalf("regenerate text = %q", regenCard.Text)
	}

	// Workspace membership revocation blocks subsequent card actions.
	b.identityResolver = stubUnionResolver{resolve: func(context.Context, string, string, string) (iam.Principal, error) {
		revoked := alice
		revoked.Memberships = nil
		return revoked, nil
	}}
	revokedAction := followupAction
	revokedAction.EventID = "cb-revoked"
	if err := b.HandleRoleCardAction(t.Context(), conn, sender, revokedAction); !errors.As(err, &rej) {
		t.Fatalf("expected ActionRejection when workspace access revoked, got %v", err)
	}
	_ = svc
}

func TestLarkMultiTurnIsolatesPriorLiveEventsByCursorSeq(t *testing.T) {
	t.Parallel()
	orch := newAsyncCardTestOrch()
	runIDCh := make(chan string, 1)
	orch.submitHook = func(spec managed.RunSpec, _ *managed.RunRecord) {
		runIDCh <- spec.RunID
	}
	_, conn, _, b, sender := setupCardTestEnv(t, orch)

	// Turn 1 emits Seq 1..2 and finishes with CursorSeq = 2.
	if err := b.HandleInbound(t.Context(), conn, sender, makeLarkInboundEvent(conn, "ev-t1", "第一轮")); err != nil {
		t.Fatal(err)
	}
	runID := <-runIDCh
	_ = waitMatchingReply(t, sender.ch, func(r imgateway.Reply) bool { return r.Streaming })
	publishACPLiveFrame(orch.live, "ws-1", runID, 1, acp.SessionNotification{SessionId: "s1", Update: acp.StartToolCall(acp.ToolCallId("old-tc"), "旧工具")})
	publishACPLiveFrame(orch.live, "ws-1", runID, 2, acp.SessionNotification{SessionId: "s1", Update: acp.UpdateAgentMessageText("第一轮旧正文")})
	orch.updateRun("ws-1", runID, func(rec *managed.RunRecord) {
		rec.State = managed.StateWaiting
		rec.WaitKind = managed.WaitKindIdleWarm
		rec.WaitRevision = 1
		rec.CursorSeq = 2
		rec.Result.TurnCount = 1
		rec.Result.Nodes["agent"] = managed.NodeResult{OutputText: "第一轮旧正文"}
	})
	orch.live.Publish(managed.LiveEvent{WorkspaceID: "ws-1", RunID: runID, Seq: 3, Kind: "run.terminal"})
	c1 := waitMatchingReply(t, sender.ch, func(r imgateway.Reply) bool {
		return !r.Streaming && r.View != nil && r.View.Assistant != nil && r.View.Assistant.State == "completed"
	})
	if c1.Text != "第一轮旧正文" {
		t.Fatalf("turn 1 text = %q", c1.Text)
	}

	// Turn 2 must NOT replay Seq 1..2 from LiveHub ring.
	if err := b.HandleInbound(t.Context(), conn, sender, makeLarkInboundEvent(conn, "ev-t2", "第二轮")); err != nil {
		t.Fatal(err)
	}
	c2Init := waitMatchingReply(t, sender.ch, func(r imgateway.Reply) bool {
		return r.ID != c1.ID && r.Streaming
	})
	if c2Init.Text != "正在思考…" {
		t.Fatalf("turn 2 replayed stale text: %q", c2Init.Text)
	}
	publishACPLiveFrame(orch.live, "ws-1", runID, 4, acp.SessionNotification{SessionId: "s1", Update: acp.UpdateAgentMessageText("第二轮新正文")})
	orch.updateRun("ws-1", runID, func(rec *managed.RunRecord) {
		rec.State = managed.StateWaiting
		rec.WaitKind = managed.WaitKindIdleWarm
		rec.WaitRevision = 2
		rec.CursorSeq = 4
		rec.Result.TurnCount = 2
		rec.Result.Nodes["agent"] = managed.NodeResult{OutputText: "第二轮新正文"}
	})
	orch.live.Publish(managed.LiveEvent{WorkspaceID: "ws-1", RunID: runID, Seq: 5, Kind: "run.terminal"})
	c2Final := waitMatchingReply(t, sender.ch, func(r imgateway.Reply) bool {
		return r.ID == c2Init.ID && !r.Streaming && r.View != nil && r.View.Assistant != nil && r.View.Assistant.State == "completed"
	})
	if c2Final.Text != "第二轮新正文" || len(c2Final.View.Assistant.Insights.Activities) != 0 {
		t.Fatalf("turn 2 leaked turn 1 data: text=%q insights=%+v", c2Final.Text, c2Final.View.Assistant.Insights)
	}
}

func TestLarkCardFailureFallsBackToPlainTextWhenNoMessageSent(t *testing.T) {
	t.Parallel()
	orch := newAsyncCardTestOrch()
	orch.submitHook = func(_ managed.RunSpec, rec *managed.RunRecord) {
		rec.State = managed.StateWaiting
		rec.WaitKind = managed.WaitKindIdleWarm
		rec.WaitRevision = 1
		rec.Result.TurnCount = 1
		rec.Result.Nodes["agent"] = managed.NodeResult{OutputText: "兜底正文"}
	}
	_, conn, _, b, sender := setupCardTestEnv(t, orch)
	sender.errFn = func(r imgateway.Reply) error {
		if !r.PlainText {
			return errors.New("card send unavailable")
		}
		return nil
	}

	if err := b.HandleInbound(t.Context(), conn, sender, makeLarkInboundEvent(conn, "ev-fallback", "测试降级")); err != nil {
		t.Fatal(err)
	}
	fb := waitMatchingReply(t, sender.ch, func(r imgateway.Reply) bool { return r.PlainText })
	if fb.Text != "兜底正文" {
		t.Fatalf("fallback text = %q", fb.Text)
	}
}

type supervisorCardAdapter struct {
	cfg      imgateway.AdapterConfig
	startedC chan *supervisorCardAdapter
	replyCh  chan imgateway.Reply
	cancel   context.CancelFunc
}

func (a *supervisorCardAdapter) Start(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	a.cancel = cancel
	if a.cfg.OnState != nil {
		a.cfg.OnState(imgateway.StateConnected, nil)
	}
	if a.startedC != nil {
		a.startedC <- a
	}
	<-ctx.Done()
	return nil
}

func (a *supervisorCardAdapter) Stop(context.Context) error {
	if a.cancel != nil {
		a.cancel()
	}
	return nil
}

func (a *supervisorCardAdapter) SendOutbox(context.Context, imgateway.Outbox) error { return nil }

func (a *supervisorCardAdapter) SendBotReply(_ context.Context, reply imgateway.Reply) error {
	select {
	case a.replyCh <- reply:
	default:
	}
	return nil
}

func TestSupervisorWiresLarkRoleActionsAndDeliveryStore(t *testing.T) {
	t.Parallel()
	orch := newAsyncCardTestOrch()
	orch.submitHook = func(_ managed.RunSpec, rec *managed.RunRecord) {
		rec.State = managed.StateWaiting
		rec.WaitKind = managed.WaitKindApproval
		rec.WaitRevision = 1
		rec.PendingApproval = &managed.ToolApprovalRequest{ApprovalID: "apr-sup", ToolName: "deploy_prod"}
	}
	orch.resolveHook = func(_ string, dec managed.ToolApprovalDecision, rec *managed.RunRecord) {
		rec.State = managed.StateWaiting
		rec.WaitKind = managed.WaitKindIdleWarm
		rec.Result.TurnCount = 1
		rec.Result.Nodes["agent"] = managed.NodeResult{OutputText: fmt.Sprintf("approved=%v", dec.Approved)}
	}
	store := autopilot.NewMemoryStore()
	svc := &autopilot.Service{Store: store, Orch: orch, IMCipher: bridgeTestCipher{}}
	admin := iam.Principal{
		SubjectID:    "u-sup-admin",
		Status:       iam.UserActive,
		PlatformRole: iam.PlatformRoleMember,
		Memberships:  []iam.Membership{{WorkspaceID: "ws-1", Role: iam.WorkspaceAdmin}},
	}
	agent, err := svc.SaveAgent(t.Context(), admin, autopilot.ManagedAgent{
		WorkspaceID: "ws-1", Name: "Supervisor Bot", SourceMode: autopilot.SourceModeDirect,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.BindIMChannel(t.Context(), admin, "ws-1", agent.ID, autopilot.BindIMChannelInput{
		Provider:    "lark",
		Credentials: map[string]string{"appId": "cli_sup_1", "appSecret": "sec_1"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PublishAgent(t.Context(), admin, "ws-1", agent.ID); err != nil {
		t.Fatal(err)
	}

	created := make(chan *supervisorCardAdapter, 2)
	open := func(cfg imgateway.AdapterConfig) (imgateway.Adapter, error) {
		return &supervisorCardAdapter{cfg: cfg, startedC: created, replyCh: make(chan imgateway.Reply, 16)}, nil
	}
	reg, err := imgateway.NewRegistry(imgateway.Provider{ID: "lark", Open: open})
	if err != nil {
		t.Fatal(err)
	}
	sup, err := NewSupervisor(Config{Service: svc, Registry: reg, ReplyPollInterval: 10 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if err := sup.ReconcileOnce(ctx); err != nil {
		t.Fatal(err)
	}
	adapter := <-created
	if adapter.cfg.RoleActions == nil || adapter.cfg.BotReplies == nil {
		t.Fatalf("supervisor did not wire RoleActions/BotReplies: %+v", adapter.cfg)
	}

	ev := imgateway.InboundEvent{
		Provider:              "lark",
		TenantID:              adapter.cfg.RoleIngress.ExternalScope,
		ExternalChatID:        "oc_sup_1",
		EventID:               "ev_sup_1",
		ExternalMessageID:     "om_sup_1",
		SenderExternalID:      "ou_sup_1",
		ChatType:              imgateway.ChatTypeDirect,
		Text:                  "发布",
		ConnectionID:          adapter.cfg.RoleIngress.ConnectionID,
		ManagedAgentID:        agent.ID,
		ExternalScope:         adapter.cfg.RoleIngress.ExternalScope,
		ReceiverExternalBotID: adapter.cfg.RoleIngress.ExternalBotID,
		BindingGeneration:     1,
		SenderKind:            imgateway.SenderKindUser,
	}
	if err := adapter.cfg.HandleInbound(ctx, ev); err != nil {
		t.Fatal(err)
	}
	aprCard := waitMatchingReply(t, adapter.replyCh, func(r imgateway.Reply) bool {
		return r.View != nil && r.View.Assistant != nil && r.View.Assistant.State == "confirmation_required"
	})
	if err := adapter.cfg.BotReplies.SaveReplyDelivery(ctx, imgateway.Reply{
		ID:                aprCard.ID,
		ConnectionID:      aprCard.ConnectionID,
		ExternalMessageID: "om_card_sup_1",
	}, []byte(`{"cardId":"card_sup"}`)); err != nil {
		t.Fatal(err)
	}
	if err := adapter.cfg.RoleActions.HandleRoleCardAction(ctx, imgateway.RoleCardActionEvent{
		Role:              adapter.cfg.RoleIngress,
		Provider:          "lark",
		TenantID:          adapter.cfg.RoleIngress.ExternalScope,
		ExternalChatID:    "oc_sup_1",
		ExternalMessageID: "om_card_sup_1",
		SenderExternalID:  "ou_sup_1",
		EventID:           "cb_sup_1",
		Action: imgateway.CardAction{
			Action:  "assistant_confirm",
			ReplyID: aprCard.ID,
			Control: &imgateway.ControlAction{Revision: aprCard.View.Assistant.Version, Value: "apr-sup"},
		},
	}); err != nil {
		t.Fatalf("RoleActions callback err=%v", err)
	}
	doneCard := waitMatchingReply(t, adapter.replyCh, func(r imgateway.Reply) bool {
		return r.ID == aprCard.ID && r.View != nil && r.View.Assistant != nil && r.View.Assistant.State == "completed"
	})
	if doneCard.Text != "approved=true" {
		t.Fatalf("doneCard text = %q", doneCard.Text)
	}
}
