package autopilotim_test

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/autopilotim"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

type stubCipher struct{}

func (stubCipher) Version() string { return "v1" }
func (stubCipher) Wrap(_ context.Context, plaintext, aad []byte) (string, error) {
	return base64.StdEncoding.EncodeToString(append(append([]byte(nil), aad...), append([]byte("::"), plaintext...)...)), nil
}
func (stubCipher) Unwrap(_ context.Context, _, encoded string, aad []byte) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, err
	}
	return []byte(strings.TrimPrefix(string(raw), string(aad)+"::")), nil
}

type fakeIMAdapter struct {
	cfg      imgateway.AdapterConfig
	startedC chan *fakeIMAdapter
	mu       sync.Mutex
	started  bool
	stopped  bool
	replies  []imgateway.Reply
	replyCh  chan imgateway.Reply
	cancel   context.CancelFunc
	webCalls int
}

func (a *fakeIMAdapter) Start(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	a.mu.Lock()
	a.started = true
	a.cancel = cancel
	a.mu.Unlock()
	if a.cfg.OnState != nil {
		a.cfg.OnState(imgateway.StateConnected, nil)
	}
	if a.startedC != nil {
		a.startedC <- a
	}
	<-ctx.Done()
	a.mu.Lock()
	a.stopped = true
	a.mu.Unlock()
	return nil
}

func (a *fakeIMAdapter) Stop(context.Context) error {
	a.mu.Lock()
	cancel := a.cancel
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return nil
}

func (a *fakeIMAdapter) SendOutbox(context.Context, imgateway.Outbox) error { return nil }

func (a *fakeIMAdapter) SendBotReply(_ context.Context, reply imgateway.Reply) error {
	a.mu.Lock()
	a.replies = append(a.replies, reply)
	a.mu.Unlock()
	select {
	case a.replyCh <- reply:
	default:
	}
	return nil
}

func (a *fakeIMAdapter) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	a.mu.Lock()
	a.webCalls++
	a.mu.Unlock()
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"ok":true}`))
}

type stubOrch struct {
	mu           sync.Mutex
	runs         map[string]managed.RunRecord
	live         *managed.LiveHub
	submitCount  int
	turnCount    int
	approvalMode bool
}

func newStubOrch() *stubOrch {
	return &stubOrch{runs: make(map[string]managed.RunRecord), live: managed.NewLiveHub(16)}
}

func (o *stubOrch) SubmitSession(_ context.Context, spec managed.RunSpec) (managed.RunRecord, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.submitCount++
	rec := managed.RunRecord{
		WorkspaceID:  spec.WorkspaceID,
		RunID:        spec.RunID,
		State:        managed.StateWaiting,
		WaitKind:     managed.WaitKindIdleWarm,
		WaitRevision: 1,
		Result: managed.RunResult{
			TurnCount: 1,
			Nodes:     map[string]managed.NodeResult{"agent": {OutputText: "首轮回复：已收到"}},
		},
		UpdatedAt: time.Now().UTC(),
	}
	if o.approvalMode {
		rec.WaitKind = managed.WaitKindApproval
		rec.PendingApproval = &managed.ToolApprovalRequest{ApprovalID: "apr-1", ToolName: "deploy_prod"}
	}
	o.runs[spec.WorkspaceID+":"+spec.RunID] = rec
	return rec, nil
}

func (o *stubOrch) GetRun(_ context.Context, ws, runID string) (managed.RunRecord, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	rec, ok := o.runs[ws+":"+runID]
	if !ok {
		return managed.RunRecord{}, managed.ErrRunNotFound
	}
	return rec, nil
}

func (o *stubOrch) AppendSessionTurn(_ context.Context, ws, runID, input string) (managed.RunRecord, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.turnCount++
	rec := o.runs[ws+":"+runID]
	rec.State = managed.StateWaiting
	rec.WaitKind = managed.WaitKindIdleWarm
	rec.WaitRevision++
	rec.Result.TurnCount++
	rec.Result.Nodes = map[string]managed.NodeResult{"agent": {OutputText: "追问回复：" + input}}
	o.runs[ws+":"+runID] = rec
	return rec, nil
}

func (o *stubOrch) ResolveToolApproval(_ context.Context, ws, runID, _ string, _ uint64, dec managed.ToolApprovalDecision) (managed.RunRecord, bool, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	rec := o.runs[ws+":"+runID]
	rec.State = managed.StateWaiting
	rec.WaitKind = managed.WaitKindIdleWarm
	rec.WaitRevision++
	rec.PendingApproval = nil
	rec.Result.TurnCount++
	verdict := "已拒绝执行"
	if dec.Approved {
		verdict = "审批通过，已完成发布"
	}
	rec.Result.Nodes = map[string]managed.NodeResult{"agent": {OutputText: verdict}}
	o.runs[ws+":"+runID] = rec
	return rec, true, nil
}

func (o *stubOrch) CancelRun(_ context.Context, ws, runID, _ string) (managed.RunRecord, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	rec := o.runs[ws+":"+runID]
	rec.State = managed.StateCanceled
	o.runs[ws+":"+runID] = rec
	return rec, nil
}

func (o *stubOrch) Live() *managed.LiveHub { return o.live }

func newTestRegistry(t *testing.T, created chan *fakeIMAdapter) *imgateway.Registry {
	t.Helper()
	open := func(cfg imgateway.AdapterConfig) (imgateway.Adapter, error) {
		return &fakeIMAdapter{cfg: cfg, startedC: created, replyCh: make(chan imgateway.Reply, 16)}, nil
	}
	reg, err := imgateway.NewRegistry(
		imgateway.Provider{ID: "feishu", Open: open},
		imgateway.Provider{ID: "slack", Open: open},
	)
	if err != nil {
		t.Fatal(err)
	}
	return reg
}

func adminPrincipal(ws string) iam.Principal {
	return iam.Principal{
		SubjectID:    "u-admin",
		Status:       iam.UserActive,
		PlatformRole: iam.PlatformRoleMember,
		Memberships:  []iam.Membership{{WorkspaceID: ws, Role: iam.WorkspaceAdmin}},
	}
}

func waitReply(t *testing.T, ch <-chan imgateway.Reply) imgateway.Reply {
	t.Helper()
	select {
	case r := <-ch:
		return r
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for bot reply")
		return imgateway.Reply{}
	}
}

func TestSupervisorLeaseLifecycleWebhookAndInboundFlow(t *testing.T) {
	t.Parallel()
	store := autopilot.NewMemoryStore()
	orch := newStubOrch()
	svc := &autopilot.Service{Store: store, Orch: orch, IMCipher: stubCipher{}}
	admin := adminPrincipal("ws-1")

	agent, err := svc.SaveAgent(t.Context(), admin, autopilot.ManagedAgent{
		WorkspaceID: "ws-1", Name: "Ops Assistant", SourceMode: autopilot.SourceModeDirect,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	bound, err := svc.BindIMChannel(t.Context(), admin, "ws-1", agent.ID, autopilot.BindIMChannelInput{
		Provider:    "feishu",
		Credentials: map[string]string{"appId": "cli_ops_1", "appSecret": "sec_1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	connID := bound.Channels.IMBindings[0].ConnectionID

	created1 := make(chan *fakeIMAdapter, 4)
	sup1, err := autopilotim.NewSupervisor(autopilotim.Config{
		Service:           svc,
		Registry:          newTestRegistry(t, created1),
		Owner:             "pod-1",
		ReplyPollInterval: 10 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Unpublished agent must not start adapter.
	if err := sup1.ReconcileOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-created1:
		t.Fatal("unpublished agent unexpectedly started IM adapter")
	default:
	}

	// Publish agent -> pod-1 acquires lease and starts adapter.
	if _, err := svc.PublishAgent(t.Context(), admin, "ws-1", agent.ID); err != nil {
		t.Fatal(err)
	}
	ctx1, cancel1 := context.WithCancel(t.Context())
	defer cancel1()
	if err := sup1.ReconcileOnce(ctx1); err != nil {
		t.Fatal(err)
	}
	adapter := <-created1

	// Second replica cannot steal active lease.
	created2 := make(chan *fakeIMAdapter, 4)
	sup2, err := autopilotim.NewSupervisor(autopilotim.Config{
		Service:  svc,
		Registry: newTestRegistry(t, created2),
		Owner:    "pod-2",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := sup2.ReconcileOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-created2:
		t.Fatal("second replica stole active lease")
	default:
	}

	// Inbound user message creates session and sends async reply.
	ev := imgateway.InboundEvent{
		Provider:              "feishu",
		TenantID:              adapter.cfg.RoleIngress.ExternalScope,
		ExternalChatID:        "oc_chat_1",
		EventID:               "evt_1",
		ExternalMessageID:     "om_1",
		SenderExternalID:      "ou_user_1",
		ChatType:              imgateway.ChatTypeDirect,
		Text:                  "检查线上延迟",
		ConnectionID:          connID,
		ManagedAgentID:        agent.ID,
		ExternalScope:         adapter.cfg.RoleIngress.ExternalScope,
		ReceiverExternalBotID: adapter.cfg.RoleIngress.ExternalBotID,
		BindingGeneration:     1,
		SenderKind:            imgateway.SenderKindUser,
	}
	if err := adapter.cfg.HandleInbound(t.Context(), ev); err != nil {
		t.Fatal(err)
	}
	first := waitReply(t, adapter.replyCh)
	if first.Text != "首轮回复：已收到" {
		t.Fatalf("first reply = %q", first.Text)
	}

	// Duplicate EventID is deduplicated.
	if err := adapter.cfg.HandleInbound(t.Context(), ev); err != nil {
		t.Fatal(err)
	}
	if orch.submitCount != 1 {
		t.Fatalf("duplicate event triggered submitCount = %d", orch.submitCount)
	}

	// Second turn in same chat reuses existing session.
	ev2 := ev
	ev2.EventID = "evt_2"
	ev2.Text = "再查一下数据库"
	if err := adapter.cfg.HandleInbound(t.Context(), ev2); err != nil {
		t.Fatal(err)
	}
	second := waitReply(t, adapter.replyCh)
	if second.Text != "追问回复：再查一下数据库" || orch.turnCount != 1 {
		t.Fatalf("second reply = %q turnCount=%d", second.Text, orch.turnCount)
	}

	// /new resets route so next message starts fresh session.
	evReset := ev
	evReset.EventID = "evt_reset"
	evReset.Text = "/new"
	if err := adapter.cfg.HandleInbound(t.Context(), evReset); err != nil {
		t.Fatal(err)
	}
	if resetReply := waitReply(t, adapter.replyCh); !strings.Contains(resetReply.Text, "已开启新会话") {
		t.Fatalf("reset reply = %q", resetReply.Text)
	}
	ev3 := ev
	ev3.EventID = "evt_3"
	ev3.Text = "全新问题"
	if err := adapter.cfg.HandleInbound(t.Context(), ev3); err != nil {
		t.Fatal(err)
	}
	_ = waitReply(t, adapter.replyCh)
	if orch.submitCount != 2 {
		t.Fatalf("expected new session after /new, submitCount = %d", orch.submitCount)
	}

	// Disable stops adapter cleanly.
	if _, err := svc.SetIMChannelState(t.Context(), admin, "ws-1", agent.ID, "feishu", false); err != nil {
		t.Fatal(err)
	}
	if err := sup1.ReconcileOnce(ctx1); err != nil {
		t.Fatal(err)
	}
	adapter.mu.Lock()
	stopped := adapter.stopped
	adapter.mu.Unlock()
	if !stopped {
		t.Fatal("disabled binding did not stop running adapter")
	}
}

func TestApprovalFlowAndSlackWebhookDispatch(t *testing.T) {
	t.Parallel()
	store := autopilot.NewMemoryStore()
	orch := newStubOrch()
	orch.approvalMode = true
	svc := &autopilot.Service{Store: store, Orch: orch, IMCipher: stubCipher{}}
	admin := adminPrincipal("ws-1")

	agent, err := svc.SaveAgent(t.Context(), admin, autopilot.ManagedAgent{
		WorkspaceID: "ws-1", Name: "Deploy Bot", SourceMode: autopilot.SourceModeDirect,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	bound, err := svc.BindIMChannel(t.Context(), admin, "ws-1", agent.ID, autopilot.BindIMChannelInput{
		Provider:    "slack",
		Credentials: map[string]string{"appId": "A01DEPLOY", "botToken": "xoxb-deploy", "signingSecret": "sign-1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PublishAgent(t.Context(), admin, "ws-1", agent.ID); err != nil {
		t.Fatal(err)
	}
	connID := bound.Channels.IMBindings[0].ConnectionID

	created := make(chan *fakeIMAdapter, 4)
	sup, err := autopilotim.NewSupervisor(autopilotim.Config{
		Service:           svc,
		Registry:          newTestRegistry(t, created),
		ReplyPollInterval: 10 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if err := sup.ReconcileOnce(ctx); err != nil {
		t.Fatal(err)
	}
	adapter := <-created

	// ServeWebhook dispatches to Slack adapter and 404s unknown connections.
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/autopilot/im/connections/{connectionId}/events", sup.ServeWebhook)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/autopilot/im/connections/"+connID+"/events", nil))
	if rec.Code != http.StatusOK || adapter.webCalls != 1 {
		t.Fatalf("webhook status = %d calls=%d", rec.Code, adapter.webCalls)
	}
	rec404 := httptest.NewRecorder()
	mux.ServeHTTP(rec404, httptest.NewRequest(http.MethodPost, "/api/v1/autopilot/im/connections/unknown/events", nil))
	if rec404.Code != http.StatusNotFound {
		t.Fatalf("unknown webhook status = %d, want 404", rec404.Code)
	}

	// Inbound message triggers approval prompt, then "同意" resolves it.
	ev := imgateway.InboundEvent{
		Provider:              "slack",
		TenantID:              adapter.cfg.RoleIngress.ExternalScope,
		ExternalChatID:        "C123",
		EventID:               "Ev1",
		ExternalMessageID:     "ts1",
		SenderExternalID:      "U1",
		ChatType:              imgateway.ChatTypeGroup,
		MentionedBot:          true,
		Text:                  "请执行生产发布",
		ConnectionID:          connID,
		ManagedAgentID:        agent.ID,
		ExternalScope:         adapter.cfg.RoleIngress.ExternalScope,
		ReceiverExternalBotID: adapter.cfg.RoleIngress.ExternalBotID,
		BindingGeneration:     1,
		SenderKind:            imgateway.SenderKindUser,
	}
	if err := adapter.cfg.HandleInbound(t.Context(), ev); err != nil {
		t.Fatal(err)
	}
	prompt := waitReply(t, adapter.replyCh)
	if !strings.Contains(prompt.Text, "deploy_prod") || !strings.Contains(prompt.Text, "同意") {
		t.Fatalf("approval prompt = %q", prompt.Text)
	}
	approveEv := ev
	approveEv.EventID = "Ev2"
	approveEv.Text = "同意"
	if err := adapter.cfg.HandleInbound(t.Context(), approveEv); err != nil {
		t.Fatal(err)
	}
	final := waitReply(t, adapter.replyCh)
	if final.Text != "审批通过，已完成发布" {
		t.Fatalf("final reply = %q", final.Text)
	}

	// Unbind revokes connection and stops adapter.
	if _, err := svc.UnbindIMChannel(t.Context(), admin, "ws-1", agent.ID, "slack"); err != nil {
		t.Fatal(err)
	}
	if err := sup.ReconcileOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetIMConnection(t.Context(), connID); !errors.Is(err, autopilot.ErrNotFound) {
		t.Fatalf("expected revoked connection, got %v", err)
	}
}

func TestSupervisorRunRotationFilteringAndAllProviders(t *testing.T) {
	t.Parallel()
	store := autopilot.NewMemoryStore()
	orch := newStubOrch()
	svc := &autopilot.Service{Store: store, Orch: orch, IMCipher: stubCipher{}}
	admin := adminPrincipal("ws-1")

	agent, err := svc.SaveAgent(t.Context(), admin, autopilot.ManagedAgent{
		WorkspaceID: "ws-1", Name: "Multi IM", SourceMode: autopilot.SourceModeDirect,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		provider string
		creds    map[string]string
	}{
		{"lark", map[string]string{"appId": "cli_lark_1", "appSecret": "sec_lark"}},
		{"wecom", map[string]string{"botId": "wc_1", "secret": "wc_sec"}},
		{"dingtalk", map[string]string{"appKey": "dt_k", "appSecret": "dt_s", "robotCode": "dt_r"}},
	} {
		if _, err := svc.BindIMChannel(t.Context(), admin, "ws-1", agent.ID, autopilot.BindIMChannelInput{
			Provider: tc.provider, Credentials: tc.creds,
		}); err != nil {
			t.Fatalf("bind %s: %v", tc.provider, err)
		}
	}
	if _, err := svc.PublishAgent(t.Context(), admin, "ws-1", agent.ID); err != nil {
		t.Fatal(err)
	}

	created := make(chan *fakeIMAdapter, 16)
	open := func(cfg imgateway.AdapterConfig) (imgateway.Adapter, error) {
		return &fakeIMAdapter{cfg: cfg, startedC: created, replyCh: make(chan imgateway.Reply, 16)}, nil
	}
	reg, err := imgateway.NewRegistry(
		imgateway.Provider{ID: "lark", Open: open},
		imgateway.Provider{ID: "wecom", Open: open},
		imgateway.Provider{ID: "dingtalk", Open: open},
	)
	if err != nil {
		t.Fatal(err)
	}
	sup, err := autopilotim.NewSupervisor(autopilotim.Config{
		Service:           svc,
		Registry:          reg,
		PollInterval:      50 * time.Millisecond,
		ReplyPollInterval: 10 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	svc.OnIMChange = sup.Notify

	runCtx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- sup.Run(runCtx) }()

	// Wait for all 3 providers to start.
	adapters := make(map[string]*fakeIMAdapter)
	for range 3 {
		a := <-created
		adapters[a.cfg.Provider] = a
	}
	larkAdapter := adapters["lark"]

	// Non-user sender and unmentioned group message are ignored.
	baseEv := imgateway.InboundEvent{
		Provider:              "lark",
		TenantID:              larkAdapter.cfg.RoleIngress.ExternalScope,
		ExternalChatID:        "oc_grp_1",
		EventID:               "ev_ignore_1",
		ExternalMessageID:     "om_ignore_1",
		SenderExternalID:      "ou_bot",
		ChatType:              imgateway.ChatTypeGroup,
		MentionedBot:          false,
		Text:                  "hello",
		ConnectionID:          larkAdapter.cfg.RoleIngress.ConnectionID,
		ManagedAgentID:        agent.ID,
		ExternalScope:         larkAdapter.cfg.RoleIngress.ExternalScope,
		ReceiverExternalBotID: larkAdapter.cfg.RoleIngress.ExternalBotID,
		BindingGeneration:     1,
		SenderKind:            imgateway.SenderKindBot,
	}
	_ = larkAdapter.cfg.HandleInbound(t.Context(), baseEv)
	baseEv.SenderKind = imgateway.SenderKindUser
	baseEv.EventID = "ev_ignore_2"
	_ = larkAdapter.cfg.HandleInbound(t.Context(), baseEv)
	if orch.submitCount != 0 {
		t.Fatalf("ignored events created session: %d", orch.submitCount)
	}

	// Bare @Bot mention replies with usage hint.
	emptyEv := baseEv
	emptyEv.EventID = "ev_empty"
	emptyEv.MentionedBot = true
	emptyEv.Text = "@_bot_1"
	emptyEv.Mentions = []imgateway.Mention{{Key: "@_bot_1", IsBot: true}}
	if err := larkAdapter.cfg.HandleInbound(t.Context(), emptyEv); err != nil {
		t.Fatal(err)
	}
	hint := waitReply(t, larkAdapter.replyCh)
	if !strings.Contains(hint.Text, "/new") {
		t.Fatalf("empty mention hint = %q", hint.Text)
	}

	// Rebinding credentials rotates revision and triggers immediate supervisor restart via Notify.
	if _, err := svc.BindIMChannel(t.Context(), admin, "ws-1", agent.ID, autopilot.BindIMChannelInput{
		Provider: "lark", Credentials: map[string]string{"appId": "cli_lark_1", "appSecret": "sec_lark_v2"},
	}); err != nil {
		t.Fatal(err)
	}
	rotated := <-created
	if rotated.cfg.AppSecret != "sec_lark_v2" {
		t.Fatalf("rotated secret = %q, want sec_lark_v2", rotated.cfg.AppSecret)
	}

	// Health callback maps reconnecting & failure states without error.
	rotated.cfg.OnState(imgateway.StateReconnecting, nil)
	rotated.cfg.OnState(imgateway.StateConnectionFailed, errors.New("boom"))

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Supervisor.Run err = %v", err)
	}
}
