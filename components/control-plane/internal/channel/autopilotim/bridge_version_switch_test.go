package autopilotim

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

type versionSwitchOrch struct {
	mu      sync.Mutex
	runs    map[string]managed.RunRecord
	live    *managed.LiveHub
	specs   []managed.RunSpec
	submits int
	turns   int
	apprs   int
}

func newVersionSwitchOrch() *versionSwitchOrch {
	return &versionSwitchOrch{
		runs: make(map[string]managed.RunRecord),
		live: managed.NewLiveHub(32),
	}
}

func (o *versionSwitchOrch) SubmitSession(_ context.Context, spec managed.RunSpec) (managed.RunRecord, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.submits++
	o.specs = append(o.specs, spec)
	rec := managed.RunRecord{
		WorkspaceID:  spec.WorkspaceID,
		RunID:        spec.RunID,
		State:        managed.StateWaiting,
		WaitKind:     managed.WaitKindIdleWarm,
		WaitRevision: 1,
		Result: managed.RunResult{
			TurnCount: 1,
			Nodes:     map[string]managed.NodeResult{"agent": {OutputText: "reply:" + spec.Nodes[0].Model.Instructions}},
		},
	}
	o.runs[spec.WorkspaceID+":"+spec.RunID] = rec
	return cloneTestRun(rec), nil
}

func (o *versionSwitchOrch) GetRun(_ context.Context, ws, runID string) (managed.RunRecord, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	rec, ok := o.runs[ws+":"+runID]
	if !ok {
		return managed.RunRecord{}, managed.ErrRunNotFound
	}
	return cloneTestRun(rec), nil
}

func (o *versionSwitchOrch) AppendSessionTurn(_ context.Context, ws, runID, input string) (managed.RunRecord, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.turns++
	rec := cloneTestRun(o.runs[ws+":"+runID])
	rec.WaitRevision++
	rec.Result.TurnCount++
	rec.Result.Nodes = map[string]managed.NodeResult{"agent": {OutputText: "turn:" + input}}
	o.runs[ws+":"+runID] = rec
	return cloneTestRun(rec), nil
}

func (o *versionSwitchOrch) ResolveToolApproval(_ context.Context, ws, runID, approvalID string, expectedWaitRev uint64, dec managed.ToolApprovalDecision) (managed.RunRecord, bool, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	rec := cloneTestRun(o.runs[ws+":"+runID])
	if rec.State != managed.StateWaiting || rec.WaitKind != managed.WaitKindApproval || rec.WaitRevision != expectedWaitRev || rec.PendingApproval == nil || rec.PendingApproval.ApprovalID != approvalID {
		return cloneTestRun(rec), false, managed.ErrApprovalConflict
	}
	o.apprs++
	rec.State = managed.StateWaiting
	rec.WaitKind = managed.WaitKindIdleWarm
	rec.PendingApproval = nil
	rec.WaitRevision++
	rec.Result.TurnCount++
	rec.Result.Nodes = map[string]managed.NodeResult{"agent": {OutputText: "approved:" + dec.Reason}}
	o.runs[ws+":"+runID] = rec
	return cloneTestRun(rec), true, nil
}

func (o *versionSwitchOrch) CancelRun(context.Context, string, string, string) (managed.RunRecord, error) {
	return managed.RunRecord{}, nil
}

func (o *versionSwitchOrch) Live() *managed.LiveHub { return o.live }

func (o *versionSwitchOrch) updateRun(ws, runID string, fn func(*managed.RunRecord)) {
	o.mu.Lock()
	defer o.mu.Unlock()
	rec := cloneTestRun(o.runs[ws+":"+runID])
	fn(&rec)
	o.runs[ws+":"+runID] = rec
}

func (o *versionSwitchOrch) counts() (submits, turns, apprs int, lastSpec managed.RunSpec) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.specs) > 0 {
		lastSpec = o.specs[len(o.specs)-1]
	}
	return o.submits, o.turns, o.apprs, lastSpec
}

func setupVersionSwitchBridge(t *testing.T, orch autopilot.SessionOrchestrator, assetID string, needsAuth *bool) (*autopilot.Service, autopilot.ManagedAgent, autopilot.IMConnection, iam.Principal, *Bridge, *stubAuthNotifier) {
	t.Helper()
	alice := iam.Principal{
		SubjectID:    "user-alice",
		Status:       iam.UserActive,
		PlatformRole: iam.PlatformRoleMember,
		Memberships:  []iam.Membership{{WorkspaceID: "ws-1", Role: iam.WorkspaceAdmin}},
	}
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
		ResolvePublishedCapability: func(context.Context, iam.Principal, string, automation.CapabilityRef) (assetlibrary.ResolvedCapability, error) {
			return assetlibrary.ResolvedCapability{Name: "lark", Digest: strings.Repeat("a", 64), MCP: &assetlibrary.RemoteMCP{Name: "lark"}}, nil
		},
		ResolveAuthorizedSessionMCP: func(_ context.Context, p iam.Principal, workspace, _, _ string, bindings []autopilot.MCPBinding) ([]managed.MCPServerSpec, *managed.ToolPolicySet, error) {
			if needsAuth != nil && *needsAuth {
				return nil, nil, &autopilot.MCPAuthorizationRequiredError{
					WorkspaceID: workspace, AssetID: assetID, MCPID: bindings[0].MCPID, Err: artifactruntime.ErrCredentialsRequired,
				}
			}
			return []managed.MCPServerSpec{{Name: "lark-" + p.SubjectID, Type: "http", URL: "https://mcp.example"}}, nil, nil
		},
		ResolveActivePrincipal: func(_ context.Context, id string) (iam.Principal, error) {
			if id == alice.SubjectID {
				return alice, nil
			}
			return iam.Principal{}, iam.ErrAuthenticationFailed
		},
	}

	draft, err := svc.SaveAgent(t.Context(), alice, autopilot.ManagedAgent{
		WorkspaceID:   "ws-1",
		Name:          "智能对话助手",
		Model:         "gw::m1",
		Instructions:  "v1-prompt",
		EnvironmentID: "env-1",
		SourceMode:    autopilot.SourceModeDirect,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	bound, err := svc.BindIMChannel(t.Context(), alice, "ws-1", draft.ID, autopilot.BindIMChannelInput{
		Provider:    "slack",
		Credentials: map[string]string{"appId": "A1", "botToken": "xoxb-1", "signingSecret": "sec-1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := svc.Store.GetIMConnection(t.Context(), bound.Channels.IMBindings[0].ConnectionID)
	if err != nil {
		t.Fatal(err)
	}
	notifier := &stubAuthNotifier{baseURL: "https://console.fusion.test"}
	b := newBridge(svc, nil, notifier, 0, nil, 10*time.Millisecond, nil, nil)
	t.Cleanup(b.Close)
	return svc, bound, conn, alice, b, notifier
}

func makeGenericIMEvent(conn autopilot.IMConnection, eventID, text string) imgateway.InboundEvent {
	return imgateway.InboundEvent{
		Provider:              conn.Provider,
		TenantID:              conn.ExternalScope,
		ExternalChatID:        "C123",
		EventID:               eventID,
		ExternalMessageID:     "m-" + eventID,
		SenderExternalID:      "u-im-1",
		ChatType:              imgateway.ChatTypeDirect,
		Text:                  text,
		ConnectionID:          conn.ID,
		ManagedAgentID:        conn.AgentID,
		ExternalScope:         conn.ExternalScope,
		ReceiverExternalBotID: conn.ExternalBotID,
		BindingGeneration:     1,
		SenderKind:            imgateway.SenderKindUser,
	}
}

func publishAgentReleaseHelper(t *testing.T, svc *autopilot.Service, p iam.Principal, agentID string) autopilot.ManagedAgentVersion {
	t.Helper()
	ctx := iam.WithPrincipal(t.Context(), p)
	preview, err := svc.PreviewAgentRelease(ctx, p, "ws-1", agentID)
	if err != nil || !preview.InteractionAvailable {
		t.Fatalf("PreviewAgentRelease = %+v, err=%v", preview, err)
	}
	ver, err := svc.PublishAgentRelease(ctx, p, "ws-1", agentID, autopilot.PublishInput{
		IdempotencyKey:        "pub-" + preview.PreviewDigest,
		PreviewDigest:         preview.PreviewDigest,
		ExpectedDraftRevision: preview.DraftRevision,
	})
	if err != nil {
		t.Fatalf("PublishAgentRelease err=%v", err)
	}
	return ver
}

func bindFeishuAndResolveAlice(t *testing.T, svc *autopilot.Service, agentID string, alice iam.Principal, b *Bridge) autopilot.IMConnection {
	t.Helper()
	bound, err := svc.BindIMChannel(t.Context(), alice, "ws-1", agentID, autopilot.BindIMChannelInput{
		Provider:    "feishu",
		Credentials: map[string]string{"appId": "cli_feishu_" + agentID, "appSecret": "sec_1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	var feishuConnID string
	for _, ib := range bound.Channels.IMBindings {
		if ib.Provider == "feishu" {
			feishuConnID = ib.ConnectionID
		}
	}
	conn, err := svc.Store.GetIMConnection(t.Context(), feishuConnID)
	if err != nil {
		t.Fatal(err)
	}
	b.identityResolver = stubUnionResolver{resolve: func(_ context.Context, _, tenantID, unionID string) (iam.Principal, error) {
		if tenantID == "tenant-1" && unionID == "on_alice" {
			return alice, nil
		}
		return iam.Principal{}, iam.ErrAuthenticationFailed
	}}
	return conn
}

func TestBridgeFollowLatestAutoSwitchesIdleWarmAndIdleColdSessions(t *testing.T) {
	t.Parallel()
	const larkAssetID = "0549f699-d51f-46a1-a1c3-478614d8dcf8"
	orch := newVersionSwitchOrch()
	svc, agent, _, alice, b, _ := setupVersionSwitchBridge(t, orch, larkAssetID, nil)
	conn := bindFeishuAndResolveAlice(t, svc, agent.ID, alice, b)
	publishAgentReleaseHelper(t, svc, alice, agent.ID)
	sender := newCardDeliverySender(b.deliveryStore())

	// Turn 1: creates v1 session.
	if err := b.HandleInbound(t.Context(), conn, sender, makeLarkInboundEvent(conn, "ev-1", "hi v1")); err != nil {
		t.Fatal(err)
	}
	r1 := waitMatchingReply(t, sender.ch, func(r imgateway.Reply) bool {
		return !r.Streaming && r.View != nil && r.View.Assistant != nil && r.View.Assistant.State == "completed"
	})
	if !strings.Contains(r1.Text, "v1-prompt") {
		t.Fatalf("turn 1 reply = %q", r1.Text)
	}
	route1, err := svc.Store.GetIMRoute(t.Context(), conn.ID, "oc_chat_1", "om_thread_1")
	if err != nil {
		t.Fatal(err)
	}

	// Turn 2: same published version reuses v1 session.
	if err := b.HandleInbound(t.Context(), conn, sender, makeLarkInboundEvent(conn, "ev-2", "follow v1")); err != nil {
		t.Fatal(err)
	}
	r2 := waitMatchingReply(t, sender.ch, func(r imgateway.Reply) bool {
		return r.ID != r1.ID && !r.Streaming && r.View != nil && r.View.Assistant != nil && r.View.Assistant.State == "completed"
	})
	if r2.Text != "turn:follow v1" {
		t.Fatalf("turn 2 reply = %q", r2.Text)
	}
	submits, turns, _, _ := orch.counts()
	if submits != 1 || turns != 1 {
		t.Fatalf("before v2 publish: submits=%d turns=%d", submits, turns)
	}

	// Update prompt & add MCP binding, then publish v2.
	latest, err := svc.GetAgent(t.Context(), alice, "ws-1", agent.ID)
	if err != nil {
		t.Fatal(err)
	}
	latest.Instructions = "v2-prompt"
	latest.MCPBindings = []autopilot.MCPBinding{{MCPID: "mcp/" + larkAssetID + "@1.0.0", CredentialMode: autopilot.CredentialModeWorkspace}}
	if _, err := svc.SaveAgent(t.Context(), alice, latest, latest.Revision); err != nil {
		t.Fatal(err)
	}
	publishAgentReleaseHelper(t, svc, alice, agent.ID)

	// Turn 3: idle_warm v1 session automatically switches to v2 session.
	if err := b.HandleInbound(t.Context(), conn, sender, makeLarkInboundEvent(conn, "ev-3", "hi v2")); err != nil {
		t.Fatal(err)
	}
	r3 := waitMatchingReply(t, sender.ch, func(r imgateway.Reply) bool {
		return r.ID != r2.ID && !r.Streaming && r.View != nil && r.View.Assistant != nil && r.View.Assistant.State == "completed"
	})
	if !strings.Contains(r3.Text, "v2-prompt") {
		t.Fatalf("turn 3 reply = %q, want v2-prompt", r3.Text)
	}
	submits, turns, _, lastSpec := orch.counts()
	if submits != 2 || turns != 1 {
		t.Fatalf("after v2 switch: submits=%d turns=%d", submits, turns)
	}
	if lastSpec.Nodes[0].Materialize == nil || len(lastSpec.Nodes[0].Materialize.MCPServers) != 1 {
		t.Fatalf("v2 runSpec missing MCPServers: %+v", lastSpec.Nodes[0].Materialize)
	}
	route2, err := svc.Store.GetIMRoute(t.Context(), conn.ID, "oc_chat_1", "om_thread_1")
	if err != nil || route2.SessionID == route1.SessionID {
		t.Fatalf("route did not switch: route1=%s route2=%s err=%v", route1.SessionID, route2.SessionID, err)
	}
	sess2, _, err := svc.GetSession(t.Context(), "ws-1", route2.SessionID)
	if err != nil || sess2.AgentVersion != 2 {
		t.Fatalf("sess2 = %+v, err=%v", sess2, err)
	}

	// Turn 4: reuses v2 session.
	if err := b.HandleInbound(t.Context(), conn, sender, makeLarkInboundEvent(conn, "ev-4", "follow v2")); err != nil {
		t.Fatal(err)
	}
	r4 := waitMatchingReply(t, sender.ch, func(r imgateway.Reply) bool {
		return r.ID != r3.ID && !r.Streaming && r.View != nil && r.View.Assistant != nil && r.View.Assistant.State == "completed"
	})
	if r4.Text != "turn:follow v2" {
		t.Fatalf("turn 4 reply = %q", r4.Text)
	}

	// Mark v2 session idle_cold, publish v3, and verify idle_cold also auto-switches.
	orch.updateRun("ws-1", sess2.ManagedRunID, func(rec *managed.RunRecord) {
		rec.WaitKind = managed.WaitKindIdleCold
	})
	latest, err = svc.GetAgent(t.Context(), alice, "ws-1", agent.ID)
	if err != nil {
		t.Fatal(err)
	}
	latest.Instructions = "v3-prompt"
	if _, err := svc.SaveAgent(t.Context(), alice, latest, latest.Revision); err != nil {
		t.Fatal(err)
	}
	publishAgentReleaseHelper(t, svc, alice, agent.ID)

	if err := b.HandleInbound(t.Context(), conn, sender, makeLarkInboundEvent(conn, "ev-5", "hi v3")); err != nil {
		t.Fatal(err)
	}
	r5 := waitMatchingReply(t, sender.ch, func(r imgateway.Reply) bool {
		return r.ID != r4.ID && !r.Streaming && r.View != nil && r.View.Assistant != nil && r.View.Assistant.State == "completed"
	})
	if !strings.Contains(r5.Text, "v3-prompt") {
		t.Fatalf("turn 5 reply = %q, want v3-prompt", r5.Text)
	}
	route3, err := svc.Store.GetIMRoute(t.Context(), conn.ID, "oc_chat_1", "om_thread_1")
	if err != nil || route3.SessionID == route2.SessionID {
		t.Fatalf("route did not switch on idle_cold: route2=%s route3=%s err=%v", route2.SessionID, route3.SessionID, err)
	}
	sess3, _, err := svc.GetSession(t.Context(), "ws-1", route3.SessionID)
	if err != nil || sess3.AgentVersion != 3 {
		t.Fatalf("sess3 = %+v, err=%v", sess3, err)
	}
}

func TestBridgePinnedVersionControlsSwitchingAndRollback(t *testing.T) {
	t.Parallel()
	orch := newVersionSwitchOrch()
	svc, agent, conn, alice, b, _ := setupVersionSwitchBridge(t, orch, "asset-unused", nil)
	publishAgentReleaseHelper(t, svc, alice, agent.ID)

	// Pin IM channel to v1.
	cur, err := svc.GetAgent(t.Context(), alice, "ws-1", agent.ID)
	if err != nil {
		t.Fatal(err)
	}
	cur.Channels.IMVersionMode = autopilot.VersionModePinned
	cur.Channels.IMPinnedVersion = 1
	if _, err := svc.SaveAgent(t.Context(), alice, cur, cur.Revision); err != nil {
		t.Fatal(err)
	}

	sender := newRecordingSender()
	if err := b.HandleInbound(t.Context(), conn, sender, makeGenericIMEvent(conn, "ev-p1", "msg1")); err != nil {
		t.Fatal(err)
	}
	<-sender.ch

	// Publish v2 while still pinned to v1 -> existing v1 session stays on v1.
	cur, err = svc.GetAgent(t.Context(), alice, "ws-1", agent.ID)
	if err != nil {
		t.Fatal(err)
	}
	cur.Instructions = "v2-prompt"
	if _, err := svc.SaveAgent(t.Context(), alice, cur, cur.Revision); err != nil {
		t.Fatal(err)
	}
	publishAgentReleaseHelper(t, svc, alice, agent.ID)

	if err := b.HandleInbound(t.Context(), conn, sender, makeGenericIMEvent(conn, "ev-p2", "msg2")); err != nil {
		t.Fatal(err)
	}
	r2 := <-sender.ch
	if r2.Text != "turn:msg2" {
		t.Fatalf("pinned v1 should stay on v1 session, got %q", r2.Text)
	}

	// Switch pinned version to v2 -> next message creates v2 session.
	cur, err = svc.GetAgent(t.Context(), alice, "ws-1", agent.ID)
	if err != nil {
		t.Fatal(err)
	}
	cur.Channels.IMPinnedVersion = 2
	if _, err := svc.SaveAgent(t.Context(), alice, cur, cur.Revision); err != nil {
		t.Fatal(err)
	}
	if err := b.HandleInbound(t.Context(), conn, sender, makeGenericIMEvent(conn, "ev-p3", "msg3")); err != nil {
		t.Fatal(err)
	}
	r3 := <-sender.ch
	if !strings.Contains(r3.Text, "v2-prompt") {
		t.Fatalf("expected switch to pinned v2, got %q", r3.Text)
	}
	routeV2, _ := svc.Store.GetIMRoute(t.Context(), conn.ID, "C123", "")
	sessV2, _, _ := svc.GetSession(t.Context(), "ws-1", routeV2.SessionID)
	if sessV2.AgentVersion != 2 {
		t.Fatalf("sessV2.AgentVersion = %d, want 2", sessV2.AgentVersion)
	}

	// Roll back pinned version to v1 -> next message creates a fresh v1 session.
	cur, err = svc.GetAgent(t.Context(), alice, "ws-1", agent.ID)
	if err != nil {
		t.Fatal(err)
	}
	cur.Channels.IMPinnedVersion = 1
	if _, err := svc.SaveAgent(t.Context(), alice, cur, cur.Revision); err != nil {
		t.Fatal(err)
	}
	if err := b.HandleInbound(t.Context(), conn, sender, makeGenericIMEvent(conn, "ev-p4", "msg4")); err != nil {
		t.Fatal(err)
	}
	r4 := <-sender.ch
	if !strings.Contains(r4.Text, "v1-prompt") {
		t.Fatalf("expected rollback switch to pinned v1, got %q", r4.Text)
	}
	routeRollback, _ := svc.Store.GetIMRoute(t.Context(), conn.ID, "C123", "")
	sessRollback, _, _ := svc.GetSession(t.Context(), "ws-1", routeRollback.SessionID)
	if sessRollback.AgentVersion != 1 || routeRollback.SessionID == routeV2.SessionID {
		t.Fatalf("rollback session = %+v", sessRollback)
	}
}

func TestBridgeDoesNotInterruptRunningOrWaitingApprovalSessionOnNewPublish(t *testing.T) {
	t.Parallel()
	orch := newVersionSwitchOrch()
	svc, agent, conn, alice, b, _ := setupVersionSwitchBridge(t, orch, "asset-unused", nil)
	publishAgentReleaseHelper(t, svc, alice, agent.ID)
	sender := newRecordingSender()

	if err := b.HandleInbound(t.Context(), conn, sender, makeGenericIMEvent(conn, "ev-g1", "start")); err != nil {
		t.Fatal(err)
	}
	<-sender.ch
	route1, _ := svc.Store.GetIMRoute(t.Context(), conn.ID, "C123", "")
	sess1, _, _ := svc.GetSession(t.Context(), "ws-1", route1.SessionID)

	// Publish v2 while v1 session is running.
	orch.updateRun("ws-1", sess1.ManagedRunID, func(rec *managed.RunRecord) {
		rec.State = managed.StateRunning
		rec.WaitKind = managed.WaitKindNone
	})
	cur, _ := svc.GetAgent(t.Context(), alice, "ws-1", agent.ID)
	cur.Instructions = "v2-prompt"
	_, _ = svc.SaveAgent(t.Context(), alice, cur, cur.Revision)
	publishAgentReleaseHelper(t, svc, alice, agent.ID)

	if err := b.HandleInbound(t.Context(), conn, sender, makeGenericIMEvent(conn, "ev-g2", "during running")); err != nil {
		t.Fatal(err)
	}
	rRunning := <-sender.ch
	if !strings.Contains(rRunning.Text, "正在处理上一轮请求") {
		t.Fatalf("expected running guard reply, got %q", rRunning.Text)
	}
	submits, _, _, _ := orch.counts()
	if submits != 1 {
		t.Fatalf("running session should not switch, submits=%d", submits)
	}

	// Transition v1 session to waiting_approval; approval message must resolve on v1 session.
	orch.updateRun("ws-1", sess1.ManagedRunID, func(rec *managed.RunRecord) {
		rec.State = managed.StateWaiting
		rec.WaitKind = managed.WaitKindApproval
		rec.WaitRevision = 2
		rec.PendingApproval = &managed.ToolApprovalRequest{
			ApprovalID: "apr-1", ToolName: "docs/write", NodeID: "agent", Attempt: 1,
		}
	})
	if err := b.HandleInbound(t.Context(), conn, sender, makeGenericIMEvent(conn, "ev-g3", "同意")); err != nil {
		t.Fatal(err)
	}
	rApr := <-sender.ch
	if rApr.Text != "approved:同意" {
		t.Fatalf("approval reply = %q", rApr.Text)
	}
	submits, _, apprs, _ := orch.counts()
	if submits != 1 || apprs != 1 {
		t.Fatalf("approval should resolve on v1 session: submits=%d apprs=%d", submits, apprs)
	}

	// Now v1 session is idle_warm again -> next message switches to v2.
	if err := b.HandleInbound(t.Context(), conn, sender, makeGenericIMEvent(conn, "ev-g4", "after idle")); err != nil {
		t.Fatal(err)
	}
	rSwitched := <-sender.ch
	if !strings.Contains(rSwitched.Text, "v2-prompt") {
		t.Fatalf("expected switch after idle, got %q", rSwitched.Text)
	}
	submits, _, _, _ = orch.counts()
	if submits != 2 {
		t.Fatalf("expected submits=2 after switch, got %d", submits)
	}
}

func TestBridgeCardFollowupAndRegenerateAutoSwitchVersion(t *testing.T) {
	t.Parallel()
	orch := newAsyncCardTestOrch()
	runIDCh := make(chan string, 4)
	orch.submitHook = func(spec managed.RunSpec, rec *managed.RunRecord) {
		rec.State = managed.StateWaiting
		rec.WaitKind = managed.WaitKindIdleWarm
		rec.WaitRevision = 1
		rec.Result.TurnCount = 1
		rec.Result.Nodes["agent"] = managed.NodeResult{OutputText: "ans:" + spec.Nodes[0].Model.Instructions + ":" + spec.Nodes[0].Prompt}
		runIDCh <- spec.RunID
	}
	svc, conn, alice, b, sender := setupCardTestEnv(t, orch)

	// Set initial v1 instructions via SaveAgent & PublishAgent.
	ag, err := svc.GetAgent(t.Context(), alice, "ws-1", conn.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	ag.Instructions = "card-v1"
	if _, err := svc.SaveAgent(t.Context(), alice, ag, ag.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PublishAgent(t.Context(), alice, "ws-1", conn.AgentID); err != nil {
		t.Fatal(err)
	}

	if err := b.HandleInbound(t.Context(), conn, sender, makeLarkInboundEvent(conn, "ev-c1", "第一问")); err != nil {
		t.Fatal(err)
	}
	<-runIDCh
	v1Card := waitMatchingReply(t, sender.ch, func(r imgateway.Reply) bool {
		return !r.Streaming && r.View != nil && r.View.Assistant != nil && r.View.Assistant.State == "completed"
	})
	if !strings.Contains(v1Card.Text, "card-v1") {
		t.Fatalf("v1Card text = %q", v1Card.Text)
	}
	route1, _ := svc.Store.GetIMRoute(t.Context(), conn.ID, "oc_chat_1", "om_thread_1")

	// Publish v2.
	ag, _ = svc.GetAgent(t.Context(), alice, "ws-1", conn.AgentID)
	ag.Instructions = "card-v2"
	_, _ = svc.SaveAgent(t.Context(), alice, ag, ag.Revision)
	if _, err := svc.PublishAgent(t.Context(), alice, "ws-1", conn.AgentID); err != nil {
		t.Fatal(err)
	}

	role := expectedRoleIngress(conn)
	v1CardMsgID := "om_bot_" + v1Card.ID
	// Followup on v1 card -> switches to v2 session.
	if err := b.HandleRoleCardAction(t.Context(), conn, sender, imgateway.RoleCardActionEvent{
		Role:              role,
		Provider:          "feishu",
		TenantID:          conn.ExternalScope,
		ExternalChatID:    "oc_chat_1",
		ExternalMessageID: v1CardMsgID,
		SenderExternalID:  "ou_alice",
		SenderTenantKey:   "tenant-1",
		EventID:           "cb-f1",
		Action:            imgateway.CardAction{Action: "reply_followup", ReplyID: v1Card.ID, Answer: "继续追问"},
	}); err != nil {
		t.Fatalf("followup action err=%v", err)
	}
	<-runIDCh
	v2Card := waitMatchingReply(t, sender.ch, func(r imgateway.Reply) bool {
		return r.ID != v1Card.ID && !r.Streaming && r.View != nil && r.View.Assistant != nil && r.View.Assistant.State == "completed"
	})
	if !strings.Contains(v2Card.Text, "card-v2") {
		t.Fatalf("followup should switch to v2, got %q", v2Card.Text)
	}
	route2, _ := svc.Store.GetIMRoute(t.Context(), conn.ID, "oc_chat_1", "om_thread_1")
	sess2, _, _ := svc.GetSession(t.Context(), "ws-1", route2.SessionID)
	if route2.SessionID == route1.SessionID || sess2.AgentVersion != 3 {
		t.Fatalf("unexpected route2/sess2: route1=%s route2=%s ver=%d", route1.SessionID, route2.SessionID, sess2.AgentVersion)
	}

	// Publish v3, then click reply_regenerate on the stale v1Card -> switches to v3 session.
	ag, _ = svc.GetAgent(t.Context(), alice, "ws-1", conn.AgentID)
	ag.Instructions = "card-v3"
	_, _ = svc.SaveAgent(t.Context(), alice, ag, ag.Revision)
	if _, err := svc.PublishAgent(t.Context(), alice, "ws-1", conn.AgentID); err != nil {
		t.Fatal(err)
	}

	if err := b.HandleRoleCardAction(t.Context(), conn, sender, imgateway.RoleCardActionEvent{
		Role:              role,
		Provider:          "feishu",
		TenantID:          conn.ExternalScope,
		ExternalChatID:    "oc_chat_1",
		ExternalMessageID: v1CardMsgID,
		SenderExternalID:  "ou_alice",
		SenderTenantKey:   "tenant-1",
		EventID:           "cb-r1",
		Action:            imgateway.CardAction{Action: "reply_regenerate", ReplyID: v1Card.ID},
	}); err != nil {
		t.Fatalf("regenerate action err=%v", err)
	}
	<-runIDCh
	v3Card := waitMatchingReply(t, sender.ch, func(r imgateway.Reply) bool {
		return r.ID != v1Card.ID && r.ID != v2Card.ID && !r.Streaming && r.View != nil && r.View.Assistant != nil && r.View.Assistant.State == "completed"
	})
	if !strings.Contains(v3Card.Text, "card-v3") {
		t.Fatalf("regenerate should switch to v3, got %q", v3Card.Text)
	}
	route3, _ := svc.Store.GetIMRoute(t.Context(), conn.ID, "oc_chat_1", "om_thread_1")
	sess3, _, _ := svc.GetSession(t.Context(), "ws-1", route3.SessionID)
	if route3.SessionID == route2.SessionID || sess3.AgentVersion != 4 {
		t.Fatalf("unexpected route3/sess3: route2=%s route3=%s ver=%d", route2.SessionID, route3.SessionID, sess3.AgentVersion)
	}
}

func TestBridgeOBOAuthFailureOnNewVersionPreservesSwitchOnRetry(t *testing.T) {
	t.Parallel()
	const larkAssetID = "0549f699-d51f-46a1-a1c3-478614d8dcf8"
	needsAuth := false
	orch := newVersionSwitchOrch()
	svc, agent, _, alice, b, _ := setupVersionSwitchBridge(t, orch, larkAssetID, &needsAuth)
	publishAgentReleaseHelper(t, svc, alice, agent.ID)
	conn := bindFeishuAndResolveAlice(t, svc, agent.ID, alice, b)

	sender := newRecordingSender()
	if err := b.HandleInbound(t.Context(), conn, sender, makeLarkInboundEvent(conn, "ev-obo-1", "hi v1")); err != nil {
		t.Fatal(err)
	}
	<-sender.ch
	route1, _ := svc.Store.GetIMRoute(t.Context(), conn.ID, "oc_chat_1", "om_thread_1")

	// Publish v2 with OBO MCP while Alice lacks personal credentials.
	cur, _ := svc.GetAgent(t.Context(), alice, "ws-1", agent.ID)
	cur.Instructions = "v2-obo-prompt"
	cur.MCPBindings = []autopilot.MCPBinding{{MCPID: "mcp/" + larkAssetID + "@1.0.0", CredentialMode: autopilot.CredentialModeOBO}}
	if _, err := svc.SaveAgent(t.Context(), alice, cur, cur.Revision); err != nil {
		t.Fatal(err)
	}
	publishAgentReleaseHelper(t, svc, alice, agent.ID)
	needsAuth = true

	if err := b.HandleInbound(t.Context(), conn, sender, makeLarkInboundEvent(conn, "ev-obo-2", "use lark")); err != nil {
		t.Fatal(err)
	}
	authReply := <-sender.ch
	if !strings.Contains(authReply.Text, "已通过平台助手向你私聊发送授权链接") {
		t.Fatalf("expected OBO auth reply, got %q", authReply.Text)
	}
	// Route must still remain intact on failure so next retry can switch cleanly.
	routeAfterFail, _ := svc.Store.GetIMRoute(t.Context(), conn.ID, "oc_chat_1", "om_thread_1")
	if routeAfterFail.SessionID != route1.SessionID {
		t.Fatalf("route changed on failed switch: %s -> %s", route1.SessionID, routeAfterFail.SessionID)
	}

	// After Alice authorizes OBO MCP, next inbound message switches to v2.
	needsAuth = false
	if err := b.HandleInbound(t.Context(), conn, sender, makeLarkInboundEvent(conn, "ev-obo-3", "retry use lark")); err != nil {
		t.Fatal(err)
	}
	v2Reply := waitMatchingReply(t, sender.ch, func(r imgateway.Reply) bool {
		return !r.Streaming && r.View != nil && r.View.Assistant != nil && r.View.Assistant.State == "completed"
	})
	if !strings.Contains(v2Reply.Text, "v2-obo-prompt") {
		t.Fatalf("expected v2 reply after auth, got %q", v2Reply.Text)
	}
	route2, _ := svc.Store.GetIMRoute(t.Context(), conn.ID, "oc_chat_1", "om_thread_1")
	sess2, _, _ := svc.GetSession(t.Context(), "ws-1", route2.SessionID)
	if route2.SessionID == route1.SessionID || sess2.AgentVersion != 2 {
		t.Fatalf("expected switch to v2 session, route1=%s route2=%s sess2=%+v", route1.SessionID, route2.SessionID, sess2)
	}
}
