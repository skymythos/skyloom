package autopilotim

import (
	"context"
	"encoding/base64"
	"errors"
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

type bridgeTestCipher struct{}

func (bridgeTestCipher) Version() string { return "v1" }
func (bridgeTestCipher) Wrap(_ context.Context, plaintext, aad []byte) (string, error) {
	return base64.StdEncoding.EncodeToString(append(append([]byte(nil), aad...), append([]byte("::"), plaintext...)...)), nil
}
func (bridgeTestCipher) Unwrap(_ context.Context, _, encoded string, aad []byte) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, err
	}
	return []byte(strings.TrimPrefix(string(raw), string(aad)+"::")), nil
}

type bridgeTestOrch struct {
	mu      sync.Mutex
	runs    map[string]managed.RunRecord
	live    *managed.LiveHub
	lastRun managed.RunSpec
	submits int
	turns   int
}

func newBridgeTestOrch() *bridgeTestOrch {
	return &bridgeTestOrch{runs: make(map[string]managed.RunRecord), live: managed.NewLiveHub(16)}
}

func (o *bridgeTestOrch) SubmitSession(_ context.Context, spec managed.RunSpec) (managed.RunRecord, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.submits++
	o.lastRun = spec
	rec := managed.RunRecord{
		WorkspaceID: spec.WorkspaceID, RunID: spec.RunID,
		State: managed.StateWaiting, WaitKind: managed.WaitKindIdleWarm, WaitRevision: 1,
		Result: managed.RunResult{TurnCount: 1, Nodes: map[string]managed.NodeResult{"agent": {OutputText: "ok"}}},
	}
	o.runs[spec.WorkspaceID+":"+spec.RunID] = rec
	return rec, nil
}
func (o *bridgeTestOrch) GetRun(_ context.Context, ws, runID string) (managed.RunRecord, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	rec, ok := o.runs[ws+":"+runID]
	if !ok {
		return managed.RunRecord{}, managed.ErrRunNotFound
	}
	return rec, nil
}
func (o *bridgeTestOrch) AppendSessionTurn(_ context.Context, ws, runID, input string) (managed.RunRecord, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.turns++
	rec := o.runs[ws+":"+runID]
	rec.WaitRevision++
	rec.Result.TurnCount++
	rec.Result.Nodes = map[string]managed.NodeResult{"agent": {OutputText: "turn:" + input}}
	o.runs[ws+":"+runID] = rec
	return rec, nil
}
func (o *bridgeTestOrch) ResolveToolApproval(context.Context, string, string, string, uint64, managed.ToolApprovalDecision) (managed.RunRecord, bool, error) {
	return managed.RunRecord{}, false, nil
}
func (o *bridgeTestOrch) CancelRun(context.Context, string, string, string) (managed.RunRecord, error) {
	return managed.RunRecord{}, nil
}
func (o *bridgeTestOrch) Live() *managed.LiveHub { return o.live }

type recordingSender struct {
	mu      sync.Mutex
	replies []imgateway.Reply
	ch      chan imgateway.Reply
}

func newRecordingSender() *recordingSender {
	return &recordingSender{ch: make(chan imgateway.Reply, 8)}
}

func (s *recordingSender) SendBotReply(_ context.Context, reply imgateway.Reply) error {
	s.mu.Lock()
	s.replies = append(s.replies, reply)
	s.mu.Unlock()
	s.ch <- reply
	return nil
}

type stubUnionResolver struct {
	resolve func(ctx context.Context, provider, tenantID, unionID string) (iam.Principal, error)
}

func (r stubUnionResolver) ResolvePrincipalByUnionID(ctx context.Context, provider, tenantID, unionID string) (iam.Principal, error) {
	return r.resolve(ctx, provider, tenantID, unionID)
}

type dmCall struct {
	provider, tenantID, unionID, text, dedupKey string
}

type stubAuthNotifier struct {
	baseURL string
	err     error
	mu      sync.Mutex
	calls   []dmCall
}

func (n *stubAuthNotifier) SendAuthLinkByUnionID(_ context.Context, provider, expectedTenantID, unionID, text, dedupKey string) error {
	n.mu.Lock()
	n.calls = append(n.calls, dmCall{provider: provider, tenantID: expectedTenantID, unionID: unionID, text: text, dedupKey: dedupKey})
	n.mu.Unlock()
	return n.err
}
func (n *stubAuthNotifier) ConsoleBaseURL(context.Context) string { return n.baseURL }

func TestBridgeUnionIDPrincipalOBOMCPAndAuthLinkDM(t *testing.T) {
	t.Parallel()
	const assetID = "0549f699-d51f-46a1-a1c3-478614d8dcf8"
	alice := iam.Principal{
		SubjectID: "user-alice", Status: iam.UserActive, PlatformRole: iam.PlatformRoleMember,
		Memberships: []iam.Membership{{WorkspaceID: "ws-1", Role: iam.WorkspaceMember}},
	}
	outsider := iam.Principal{
		SubjectID: "user-outsider", Status: iam.UserActive, PlatformRole: iam.PlatformRoleMember,
		Memberships: []iam.Membership{{WorkspaceID: "ws-other", Role: iam.WorkspaceMember}},
	}

	var mcpNeedsAuthForAlice bool
	orch := newBridgeTestOrch()
	svc := &autopilot.Service{
		Store: autopilot.NewMemoryStore(), Orch: orch, IMCipher: bridgeTestCipher{},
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
			return assetlibrary.ResolvedCapability{Name: "docs", Digest: strings.Repeat("a", 64), MCP: &assetlibrary.RemoteMCP{Name: "docs"}}, nil
		},
		ResolveAuthorizedSessionMCP: func(_ context.Context, p iam.Principal, workspace, _ string, _ string, bindings []autopilot.MCPBinding) ([]managed.MCPServerSpec, *managed.ToolPolicySet, error) {
			if p.SubjectID == alice.SubjectID && mcpNeedsAuthForAlice {
				return nil, nil, &autopilot.MCPAuthorizationRequiredError{
					WorkspaceID: workspace, AssetID: assetID, MCPID: bindings[0].MCPID, Err: artifactruntime.ErrCredentialsRequired,
				}
			}
			return []managed.MCPServerSpec{{Name: "docs-" + p.SubjectID, Type: "http", URL: "https://mcp.example"}}, nil, nil
		},
		ResolveActivePrincipal: func(_ context.Context, id string) (iam.Principal, error) {
			if id == alice.SubjectID {
				return alice, nil
			}
			return iam.Principal{}, iam.ErrAuthenticationFailed
		},
	}

	draft, err := svc.SaveAgent(t.Context(), alice, autopilot.ManagedAgent{
		WorkspaceID: "ws-1", Name: "OBO Feishu Bot", Model: "gw::m1", Instructions: "help",
		MCPBindings: []autopilot.MCPBinding{{MCPID: "mcp/" + assetID + "@1.0.0", CredentialMode: autopilot.CredentialModeOBO}},
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	bound, err := svc.BindIMChannel(t.Context(), alice, "ws-1", draft.ID, autopilot.BindIMChannelInput{
		Provider: "feishu", Credentials: map[string]string{"appId": "cli_role_1", "appSecret": "sec_1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := svc.Store.GetIMConnection(t.Context(), bound.Channels.IMBindings[0].ConnectionID)
	if err != nil {
		t.Fatal(err)
	}
	preview, err := svc.PreviewAgentRelease(iam.WithPrincipal(t.Context(), alice), alice, "ws-1", draft.ID)
	if err != nil || !preview.InteractionAvailable {
		t.Fatalf("preview = %+v, err=%v", preview, err)
	}
	if _, err := svc.PublishAgentRelease(iam.WithPrincipal(t.Context(), alice), alice, "ws-1", draft.ID, autopilot.PublishInput{
		IdempotencyKey: "pub-1", PreviewDigest: preview.PreviewDigest, ExpectedDraftRevision: preview.DraftRevision,
	}); err != nil {
		t.Fatal(err)
	}

	resolver := stubUnionResolver{resolve: func(_ context.Context, provider, tenantID, unionID string) (iam.Principal, error) {
		if tenantID != "tenant-1" {
			return iam.Principal{}, iam.ErrExternalIdentityNotBound
		}
		switch unionID {
		case "on_alice":
			return alice, nil
		case "on_outsider":
			return outsider, nil
		default:
			return iam.Principal{}, iam.ErrExternalIdentityNotBound
		}
	}}
	notifier := &stubAuthNotifier{baseURL: "https://console.fusion.test"}
	b := newBridge(svc, resolver, notifier, 0, nil, 10*time.Millisecond, nil, nil)
	defer b.Close()

	makeEvent := func(eventID, unionID string, chatType imgateway.ChatType) imgateway.InboundEvent {
		return imgateway.InboundEvent{
			Provider: "feishu", TenantID: conn.ExternalScope, ExternalChatID: "oc_1",
			EventID: eventID, ExternalMessageID: "om_" + eventID, SenderExternalID: "ou_" + unionID,
			SenderUnionID: unionID, SenderTenantKey: "tenant-1",
			ChatType: chatType, MentionedBot: chatType == imgateway.ChatTypeGroup,
			Text: "hello", ConnectionID: conn.ID, ManagedAgentID: conn.AgentID,
			ExternalScope: conn.ExternalScope, ReceiverExternalBotID: conn.ExternalBotID,
			BindingGeneration: 1, SenderKind: imgateway.SenderKindUser,
		}
	}

	// 1. Unbound union_id triggers platform global bot DM with login/binding links.
	sender := newRecordingSender()
	if err := b.HandleInbound(t.Context(), conn, sender, makeEvent("e-unbound", "on_unknown", imgateway.ChatTypeGroup)); err != nil {
		t.Fatal(err)
	}
	reply1 := <-sender.ch
	if !strings.Contains(reply1.Text, "已通过平台助手向你私聊发送账号授权链接") {
		t.Fatalf("unbound reply = %q", reply1.Text)
	}
	if len(notifier.calls) != 1 || notifier.calls[0].unionID != "on_unknown" || !strings.Contains(notifier.calls[0].text, "https://console.fusion.test/login") || !strings.Contains(notifier.calls[0].text, "SkyMythos 平台") || strings.Contains(notifier.calls[0].text, "Fusion 平台") {
		t.Fatalf("dm calls = %+v", notifier.calls)
	}

	// 1b. Platform bot DM failure in group chat falls back safely without leaking URL in group.
	notifier.err = errors.New("230013")
	if err := b.HandleInbound(t.Context(), conn, sender, makeEvent("e-unbound-grp-fb", "on_unknown", imgateway.ChatTypeGroup)); err != nil {
		t.Fatal(err)
	}
	reply1b := <-sender.ch
	if strings.Contains(reply1b.Text, "https://console.fusion.test") || !strings.Contains(reply1b.Text, "完成飞书账号绑定") || !strings.Contains(reply1b.Text, "SkyMythos 控制台") || strings.Contains(reply1b.Text, "Fusion 控制台") {
		t.Fatalf("group fallback leaked or unexpected = %q", reply1b.Text)
	}
	notifier.err = nil

	// 2. Bound user without workspace access is rejected cleanly.
	if err := b.HandleInbound(t.Context(), conn, sender, makeEvent("e-outsider", "on_outsider", imgateway.ChatTypeDirect)); err != nil {
		t.Fatal(err)
	}
	reply2 := <-sender.ch
	if !strings.Contains(reply2.Text, "尚未加入该托管 Agent 所属的工作区") {
		t.Fatalf("outsider reply = %q", reply2.Text)
	}

	// 3. Alice missing personal MCP credentials -> platform global bot sends personal-environment deep link.
	mcpNeedsAuthForAlice = true
	if err := b.HandleInbound(t.Context(), conn, sender, makeEvent("e-mcp-auth", "on_alice", imgateway.ChatTypeDirect)); err != nil {
		t.Fatal(err)
	}
	reply3 := <-sender.ch
	if !strings.Contains(reply3.Text, "已通过平台助手向你私聊发送授权链接") {
		t.Fatalf("mcp auth reply = %q", reply3.Text)
	}
	if len(notifier.calls) < 3 || !strings.Contains(notifier.calls[len(notifier.calls)-1].text, "/w/ws-1/personal-environment?mcp="+assetID) {
		t.Fatalf("mcp auth dm = %+v", notifier.calls[len(notifier.calls)-1])
	}

	// 4. After Alice authorizes personal MCP, session launches with Alice's principal & OBO MCP.
	mcpNeedsAuthForAlice = false
	if err := b.HandleInbound(t.Context(), conn, sender, makeEvent("e-ok", "on_alice", imgateway.ChatTypeDirect)); err != nil {
		t.Fatal(err)
	}
	reply4 := <-sender.ch
	if reply4.Text != "ok" || orch.submits != 1 || orch.lastRun.ActorUserID != alice.SubjectID {
		t.Fatalf("authorized session reply=%q submits=%d actor=%q", reply4.Text, orch.submits, orch.lastRun.ActorUserID)
	}
	if len(orch.lastRun.Nodes[0].Materialize.MCPServers) != 1 || orch.lastRun.Nodes[0].Materialize.MCPServers[0].Name != "docs-"+alice.SubjectID {
		t.Fatalf("materialized MCP = %+v", orch.lastRun.Nodes[0].Materialize)
	}

	// 5. Follow-up turn when personal MCP creds are revoked notifies MCP auth without creating a new session.
	mcpNeedsAuthForAlice = true
	if err := b.HandleInbound(t.Context(), conn, sender, makeEvent("e-turn-auth", "on_alice", imgateway.ChatTypeDirect)); err != nil {
		t.Fatal(err)
	}
	reply5 := <-sender.ch
	if !strings.Contains(reply5.Text, "已通过平台助手向你私聊发送授权链接") || orch.submits != 1 {
		t.Fatalf("follow-up mcp auth reply=%q submits=%d", reply5.Text, orch.submits)
	}
}

func TestBridgeNonLarkForbiddenReturnsReadableChineseGuidance(t *testing.T) {
	t.Parallel()
	const assetID = "0549f699-d51f-46a1-a1c3-478614d8dcf8"
	alice := iam.Principal{
		SubjectID: "user-alice", Status: iam.UserActive, PlatformRole: iam.PlatformRoleMember,
		Memberships: []iam.Membership{{WorkspaceID: "ws-1", Role: iam.WorkspaceMember}},
	}
	orch := newBridgeTestOrch()
	svc := &autopilot.Service{
		Store: autopilot.NewMemoryStore(), Orch: orch, IMCipher: bridgeTestCipher{},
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
			return assetlibrary.ResolvedCapability{Name: "docs", Digest: strings.Repeat("a", 64), MCP: &assetlibrary.RemoteMCP{Name: "docs"}}, nil
		},
		ResolveAuthorizedSessionMCP: func(_ context.Context, p iam.Principal, _ string, _ string, _ string, _ []autopilot.MCPBinding) ([]managed.MCPServerSpec, *managed.ToolPolicySet, error) {
			return []managed.MCPServerSpec{{Name: "docs-" + p.SubjectID, Type: "http", URL: "https://mcp.example"}}, nil, nil
		},
		ResolveActivePrincipal: func(_ context.Context, id string) (iam.Principal, error) {
			if id == alice.SubjectID {
				return alice, nil
			}
			return iam.Principal{}, iam.ErrAuthenticationFailed
		},
	}

	draft, err := svc.SaveAgent(t.Context(), alice, autopilot.ManagedAgent{
		WorkspaceID: "ws-1", Name: "Slack Role Bot", Model: "gw::m1", Instructions: "help",
		MCPBindings: []autopilot.MCPBinding{{MCPID: "mcp/" + assetID + "@1.0.0", CredentialMode: autopilot.CredentialModeOBO}},
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	bound, err := svc.BindIMChannel(t.Context(), alice, "ws-1", draft.ID, autopilot.BindIMChannelInput{
		Provider: "slack", Credentials: map[string]string{"appId": "A123", "botToken": "xoxb-1", "signingSecret": "sec-1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := svc.Store.GetIMConnection(t.Context(), bound.Channels.IMBindings[0].ConnectionID)
	if err != nil {
		t.Fatal(err)
	}
	preview, err := svc.PreviewAgentRelease(iam.WithPrincipal(t.Context(), alice), alice, "ws-1", draft.ID)
	if err != nil || !preview.InteractionAvailable {
		t.Fatalf("preview = %+v, err=%v", preview, err)
	}
	if _, err := svc.PublishAgentRelease(iam.WithPrincipal(t.Context(), alice), alice, "ws-1", draft.ID, autopilot.PublishInput{
		IdempotencyKey: "pub-slack", PreviewDigest: preview.PreviewDigest, ExpectedDraftRevision: preview.DraftRevision,
	}); err != nil {
		t.Fatal(err)
	}

	b := newBridge(svc, nil, nil, 0, nil, 10*time.Millisecond, nil, nil)
	defer b.Close()

	sender := newRecordingSender()
	ev := imgateway.InboundEvent{
		Provider: "slack", TenantID: conn.ExternalScope, ExternalChatID: "C123",
		EventID: "e-slack-1", ExternalMessageID: "1700.1", SenderExternalID: "U123",
		ChatType: imgateway.ChatTypeDirect, Text: "hello",
		ConnectionID: conn.ID, ManagedAgentID: conn.AgentID, ExternalScope: conn.ExternalScope,
		ReceiverExternalBotID: conn.ExternalBotID, BindingGeneration: 1, SenderKind: imgateway.SenderKindUser,
	}
	if err := b.HandleInbound(t.Context(), conn, sender, ev); err != nil {
		t.Fatal(err)
	}
	reply := <-sender.ch
	if !strings.Contains(reply.Text, "当前 IM 渠道暂未绑定平台用户身份") || !strings.Contains(reply.Text, "SkyMythos 控制台") || strings.Contains(strings.ToLower(reply.Text), "forbidden") || strings.Contains(reply.Text, "403") {
		t.Fatalf("unexpected non-lark forbidden reply = %q", reply.Text)
	}

	// Existing session route hitting ErrForbidden in appendExistingTurn also replies cleanly without starting a new session.
	sess, err := svc.CreateSession(iam.WithPrincipal(t.Context(), alice), "ws-1", draft.ID, alice.SubjectID, autopilot.CreateSessionInput{
		Channel: "slack", CallerID: "U123", ScopeKey: "im:slack:C123:", InitialMessage: "init",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Store.SaveIMRoute(t.Context(), autopilot.IMRoute{
		ConnectionID: conn.ID, ChatID: "C123", ThreadKey: "",
		WorkspaceID: "ws-1", AgentID: draft.ID, SessionID: sess.ID, UpdatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	ev2 := ev
	ev2.EventID = "e-slack-2"
	ev2.ExternalMessageID = "1700.2"
	if err := b.HandleInbound(t.Context(), conn, sender, ev2); err != nil {
		t.Fatal(err)
	}
	reply2 := <-sender.ch
	if !strings.Contains(reply2.Text, "当前 IM 渠道暂未绑定平台用户身份") || orch.submits != 1 {
		t.Fatalf("existing route non-lark forbidden reply=%q submits=%d", reply2.Text, orch.submits)
	}
}
