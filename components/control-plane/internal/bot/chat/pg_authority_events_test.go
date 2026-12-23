package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/conversationpg"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	chatcontentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

type fakePGListenConn struct {
	notices chan string
	errs    chan error
	closed  atomic.Bool
	clean   atomic.Bool
	onClose func(clean bool)
}

func newFakePGListenConn(onClose func(clean bool)) *fakePGListenConn {
	return &fakePGListenConn{
		notices: make(chan string, 64),
		errs:    make(chan error, 4),
		onClose: onClose,
	}
}

func (f *fakePGListenConn) WaitForNotification(ctx context.Context) (string, error) {
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case err := <-f.errs:
		return "", err
	case payload := <-f.notices:
		return payload, nil
	}
}

func (f *fakePGListenConn) Close(_ context.Context, clean bool) {
	if !f.closed.CompareAndSwap(false, true) {
		return
	}
	f.clean.Store(clean)
	if f.onClose != nil {
		f.onClose(clean)
	}
}

func TestPGEventHubSingleConnMultiplexAndTargetedWake(t *testing.T) {
	t.Parallel()

	var activeConns atomic.Int32
	var totalConns atomic.Int32
	var mu sync.Mutex
	var current *fakePGListenConn
	subscribed := make(chan struct{})

	hub := workspaceagent.NewPGEventHubWithConnect(func(ctx context.Context) (workspaceagent.PgListenConn, error) {
		select {
		case <-subscribed:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		active := activeConns.Add(1)
		if active > 1 {
			t.Errorf("expected at most 1 active LISTEN connection, got %d", active)
		}
		totalConns.Add(1)
		conn := newFakePGListenConn(func(bool) { activeConns.Add(-1) })
		mu.Lock()
		current = conn
		mu.Unlock()
		return conn, nil
	})
	(*hub.IdleDelayPtrForTest()) = 40 * time.Millisecond
	defer hub.CloseForTest()

	const numConvs = 8
	sigs := make([]<-chan struct{}, numConvs)
	unsubs := make([]func(), numConvs)
	for i := range numConvs {
		sigs[i], unsubs[i] = hub.SubscribeForTest(t.Context(), fmt.Sprintf("conv-%d", i))
	}
	// Second subscriber on conv-0 shares the same single PG connection.
	sig0Dup, unsub0Dup := hub.SubscribeForTest(t.Context(), "conv-0")

	// Complete the first connection only after every subscriber is registered.
	// Consume the actual reconnect broadcast before checking targeted delivery.
	close(subscribed)
	for i := range numConvs {
		waitForSignal(t, sigs[i], fmt.Sprintf("conv-%d initial broadcast", i))
	}
	waitForSignal(t, sig0Dup, "conv-0 dup initial broadcast")

	mu.Lock()
	conn := current
	mu.Unlock()

	// Targeted payload wakes only conv-0 subscribers.
	conn.notices <- `{"user_id":"u-1","conversation_id":"conv-0","seq":1}`
	waitForSignal(t, sigs[0], "conv-0 primary")
	waitForSignal(t, sig0Dup, "conv-0 secondary")
	for i := 1; i < numConvs; i++ {
		select {
		case <-sigs[i]:
			t.Fatalf("conv-%d should not have been woken for conv-0 payload", i)
		case <-time.After(15 * time.Millisecond):
		}
	}

	// Empty payload broadcasts to all active subscribers.
	conn.notices <- ""
	for i := range numConvs {
		waitForSignal(t, sigs[i], fmt.Sprintf("conv-%d broadcast", i))
	}
	waitForSignal(t, sig0Dup, "conv-0 dup broadcast")

	if got := totalConns.Load(); got != 1 {
		t.Fatalf("total connections opened = %d, want 1", got)
	}

	// Unsubscribing all subscribers triggers idle release after idleDelay.
	unsub0Dup()
	for _, u := range unsubs {
		u()
	}
	testChatPollUntil(t, time.Second, 5*time.Millisecond, func() bool {
		return activeConns.Load() == 0
	}, func() {
		t.Fatalf("expected connection to be released after idle delay, active=%d", activeConns.Load())
	})
	if !conn.clean.Load() {
		t.Fatal("expected clean UNLISTEN close on idle release")
	}
}

func testChatPollUntil(t *testing.T, timeout, interval time.Duration, check func() bool, onTimeout func()) {
	t.Helper()
	if check() {
		return
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			if check() {
				return
			}
		case <-timer.C:
			if check() {
				return
			}
			onTimeout()
			return
		}
	}
}

func TestPGEventHubReconnectWithBackoff(t *testing.T) {
	t.Parallel()

	var attempts atomic.Int32
	reconnected := make(chan struct{}, 2)
	var firstConn *fakePGListenConn

	hub := workspaceagent.NewPGEventHubWithConnect(func(context.Context) (workspaceagent.PgListenConn, error) {
		n := attempts.Add(1)
		if n == 2 {
			return nil, errors.New("transient pg dial failure")
		}
		conn := newFakePGListenConn(nil)
		if n == 1 {
			firstConn = conn
		} else {
			select {
			case reconnected <- struct{}{}:
			default:
			}
		}
		return conn, nil
	})
	(*hub.BackoffBasePtrForTest()) = 5 * time.Millisecond
	(*hub.BackoffMaxPtrForTest()) = 20 * time.Millisecond
	defer hub.CloseForTest()

	sig, unsub := hub.SubscribeForTest(t.Context(), "conv-reconn")
	defer unsub()

	waitForSignal(t, sig, "initial connect wake")
	firstConn.errs <- errors.New("eof")

	select {
	case <-reconnected:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for reconnect after error")
	}
	waitForSignal(t, sig, "reconnect broadcast wake")
	if attempts.Load() < 3 {
		t.Fatalf("expected >= 3 connect attempts (initial + failed retry + success), got %d", attempts.Load())
	}
}

func TestConvertLocalDifferentialEquivalence(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 6, 10, 30, 0, 0, time.UTC)
	delivered := now.Add(time.Second)

	conv := workspaceagent.Conversation{
		ProjectRole: "lead", Repositories: []api.RepositoryBinding{{ConnectorID: "conn-1", RepositoryURL: "https://example.com/repo.git"}},
		LocalDirectories: []api.LocalDirectoryBinding{{ID: "dir-1", Path: "/tmp/dir", Label: "Dir"}},
		MachineID:        "m-1", CLIProfileID: "cli-1", ExecutionProfileRevision: "rev-1",
		RunningTurnCount: 1, LastTurnStatus: "running", ExecutionState: "running", ProjectID: "proj-1", ThreadID: "th-1",
		ParentConversationID: "parent-1", ParentMessageID: "pm-1", ContextStartAt: &now,
		ID: "conv-1", UserID: "u-1", WorkspaceID: "ws-1", Type: workspaceagent.ConversationTypeAgentSession,
		Title: "Diff Test", ActionMode: workspaceagent.ActionModeSmartApproval, ActionModeRevision: 3,
		AgentBotID: "bot-1", AgentBotRevision: 2, EnvironmentGeneration: 9,
		RuntimeID: "claude", AssistantFeatures: []workspaceagent.AssistantFeature{workspaceagent.AssistantFeatureWorkflow},
		Archived: true, LastMessagePreview: "hi", CreatedAt: now, UpdatedAt: now, OriginChannel: "im",
	}
	msg := workspaceagent.Message{
		MessageReference: &api.MessageReference{ConversationID: "c0", MessageID: "m0", Role: "user", Text: "ref"},
		InputID:          "in-1", NativeSequence: 4,
		ThreadReferences: []api.MessageThreadReference{{ProjectID: "p", ConversationID: "c2", Relation: "dispatch", Title: "sub"}},
		TurnID:           "t-1", SkillReferences: []workspaceagent.SkillReference{{CapabilityID: "sk-1", Name: "skill", ReleaseVersion: "1"}},
		ID: "msg-1", Ordinal: 2, ConversationID: "conv-1", Role: "user", Text: "hello",
		Content: []chatcontentv1.Part{{Type: "text", Text: "hello"}}, ContentRevision: 2, Action: "send",
		Sender:    &workspaceagent.MessageAgent{Kind: "user", AgentAssetID: "a1", SessionID: "s1", DisplayName: "User"},
		Recipient: &workspaceagent.MessageAgent{Kind: "assistant", AgentAssetID: "a2", SessionID: "s2", DisplayName: "Bot"},
		CreatedAt: now, DeliveredAt: &delivered,
	}
	turn := workspaceagent.Turn{
		MainInputStop: true, SuppressMemoryCapture: true, ThreadSourceMessageID: "tsm", ThreadSourceTurnID: "tst",
		MCPSelection: &artifactruntime.Selection{}, QueuePriority: 5,
		Thinking:   &agentbotv1.ThinkingSelection{ConfigID: "think-1", Value: "enabled"},
		WorkRootID: "wr-1", CollaborationRootTurnID: "crt-1",
		Instructions: &workspaceagent.InstructionSnapshot{CapturedAt: now, Sources: []api.InstructionSource{{Kind: "personal", ID: "p1", Enabled: true}}},
		ID:           "turn-1", ConversationID: "conv-1", WorkspaceID: "ws-1", UserID: "u-1", MessageID: "msg-1", Text: "hello",
		SkillReferences: []workspaceagent.SkillReference{{CapabilityID: "sk-1", Name: "skill", ReleaseVersion: "1"}}, RetrySourceTurnID: "rt-0",
		PersonalMemorySnapshotID: "snap-1", PersonalMemorySnapshotSHA256: "abc", RequestSHA256: "def",
		Model:         workspaceagent.ModelLock{LogicalModel: "claude", ProviderID: "anthropic", ModelID: "claude-sonnet", BaseURL: "https://secret.example"},
		DesignSession: &workspaceagent.DesignSession{ID: "ds-1", AssetKind: workspaceagent.DesignAssetFlow, AssetName: "flow-1", BaseRevision: 4},
		WorkMode:      workspaceagent.WorkModePlan, Status: workspaceagent.TurnRunning, Revision: 2, NextEventSequence: 3,
		CreatedAt: now, UpdatedAt: now, CompletedAt: &delivered, FailureCode: "none", FailureMessage: "",
	}
	ev := workspaceagent.Event{
		Cursor: 7, TurnID: "turn-1", Sequence: 2, Type: workspaceagent.EventToolActivity,
		Data: json.RawMessage(`{"k":"v"}`), OccurredAt: now,
	}
	req := workspaceagent.AcceptRequest{
		ActionMode: workspaceagent.ActionModeAutomatic, Conversation: conv, CreateConversation: true,
		Message: msg, Turn: turn, Job: workspaceagent.Job{RunID: "run-1", TurnID: "turn-1", State: workspaceagent.JobQueued, AcceptedAt: now, UpdatedAt: now},
		InitialEvent: ev,
	}
	acc := workspaceagent.Acceptance{Conversation: conv, Message: msg, Turn: turn, Job: req.Job, Events: []workspaceagent.Event{ev}}
	detail := workspaceagent.ConversationDetail{
		Conversation: conv, Messages: []workspaceagent.Message{msg}, Turns: []workspaceagent.Turn{turn}, Events: []workspaceagent.Event{ev},
		Proposals: []workspaceagent.ActionProposal{{ID: "prop-1", ConversationID: "conv-1", Status: workspaceagent.ProposalPending}},
	}

	assertJSONRoundTripMatch[api.Conversation](t, "Conversation->api.Conversation", conv)
	assertJSONRoundTripMatch[api.Message](t, "Message->api.Message", msg)
	assertJSONRoundTripMatch[api.Turn](t, "Turn->api.Turn", turn)
	assertJSONRoundTripMatch[api.Event](t, "Event->api.Event", ev)
	assertJSONRoundTripMatch[api.Accept](t, "AcceptRequest->api.Accept", req)
	assertJSONRoundTripMatch[api.Accept](t, "Acceptance->api.Accept", acc)
	assertJSONRoundTripMatch[api.Detail](t, "ConversationDetail->api.Detail", detail)
	assertJSONRoundTripMatch[[]api.Event](t, "[]Event->[]api.Event", []workspaceagent.Event{ev})
	assertJSONRoundTripMatch[[]api.Turn](t, "[]Turn->[]api.Turn", []workspaceagent.Turn{turn})

	var apiConv api.Conversation
	_ = workspaceagent.ConvertLocal(conv, &apiConv)
	assertJSONRoundTripMatch[workspaceagent.Conversation](t, "api.Conversation->Conversation", apiConv)
	var apiMsg api.Message
	_ = workspaceagent.ConvertLocal(msg, &apiMsg)
	assertJSONRoundTripMatch[workspaceagent.Message](t, "api.Message->Message", apiMsg)
	var apiTurn api.Turn
	_ = workspaceagent.ConvertLocal(turn, &apiTurn)
	assertJSONRoundTripMatch[workspaceagent.Turn](t, "api.Turn->Turn", apiTurn)
	var apiEv api.Event
	_ = workspaceagent.ConvertLocal(ev, &apiEv)
	assertJSONRoundTripMatch[workspaceagent.Event](t, "api.Event->Event", apiEv)
}

func assertJSONRoundTripMatch[D any](t *testing.T, label string, in any) {
	t.Helper()
	var got D
	if err := workspaceagent.ConvertLocal(in, &got); err != nil {
		t.Fatalf("%s convertLocal err: %v", label, err)
	}
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("%s json.Marshal err: %v", label, err)
	}
	var want D
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatalf("%s json.Unmarshal err: %v", label, err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s mismatch:\n got: %#v\nwant: %#v", label, got, want)
	}
}

func TestPGConversationPageOrderingExclusionAndLoadDetail(t *testing.T) {
	t.Parallel()
	pgStore := conversationpg.NewMemoryStore(transcriptstore.NewMemoryBlobSink())
	repo := newTestPGAuthorityRepo(t, pgStore, &stubCloudExecutor{reply: "ok"})
	ctx := t.Context()

	base := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	for i := 1; i <= 4; i++ {
		id := fmt.Sprintf("conv-%d", i)
		_, err := repo.PreparePGConversationForTest(ctx, workspaceagent.Conversation{
			ID: id, UserID: "u-page", WorkspaceID: "ws-1", Type: workspaceagent.ConversationTypeAgentSession,
			Title: id, CreatedAt: base, UpdatedAt: base.Add(time.Duration(i) * time.Minute),
		})
		if err != nil {
			t.Fatalf("preparePGConversation(%s): %v", id, err)
		}
	}
	page, err := repo.PgConversationPageForTest(ctx, "u-page", "ws-1", api.ConversationListQuery{
		ExcludedIDs: []string{"conv-3"},
		Offset:      1,
		Limit:       2,
	})
	if err != nil {
		t.Fatalf("pgConversationPage: %v", err)
	}
	if page.Total != 3 || len(page.Items) != 2 || page.Items[0].ID != "conv-2" || page.Items[1].ID != "conv-1" {
		t.Fatalf("unexpected page: %+v", page)
	}
}

func waitForSignal(t *testing.T, ch <-chan struct{}, label string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(time.Second):
		t.Fatalf("timed out waiting for signal: %s", label)
	}
}

func BenchmarkPGEventHubFanout(b *testing.B) {
	conn := newFakePGListenConn(nil)
	hub := workspaceagent.NewPGEventHubWithConnect(func(context.Context) (workspaceagent.PgListenConn, error) {
		return conn, nil
	})
	defer hub.CloseForTest()

	const subscribers = 100
	sigs := make([]<-chan struct{}, subscribers)
	unsubs := make([]func(), subscribers)
	for i := range subscribers {
		sigs[i], unsubs[i] = hub.SubscribeForTest(context.Background(), fmt.Sprintf("conv-%d", i%10))
	}
	defer func() {
		for _, u := range unsubs {
			u()
		}
	}()

	payload := `{"user_id":"u-1","conversation_id":"conv-3","seq":42}`
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		hub.DispatchForTest(payload)
		for j := 3; j < subscribers; j += 10 {
			<-sigs[j]
		}
	}
}

func BenchmarkConvertLocalAcceptRequest(b *testing.B) {
	now := time.Now().UTC()
	req := workspaceagent.AcceptRequest{
		ActionMode:         workspaceagent.ActionModeAutomatic,
		CreateConversation: true,
		Conversation: workspaceagent.Conversation{
			ID: "conv-1", UserID: "u-1", WorkspaceID: "ws-1",
			Type: workspaceagent.ConversationTypeAgentSession, Title: "Bench",
			ActionMode: workspaceagent.ActionModeAutomatic, ActionModeRevision: 1,
			RuntimeID: "claude", CreatedAt: now, UpdatedAt: now,
		},
		Message: workspaceagent.Message{
			ID: "msg-1", ConversationID: "conv-1", TurnID: "turn-1",
			Role: "user", Text: "hello world",
			Content:   []chatcontentv1.Part{{Type: "text", Text: "hello world"}},
			CreatedAt: now,
		},
		Turn: workspaceagent.Turn{
			ID: "turn-1", ConversationID: "conv-1", WorkspaceID: "ws-1", UserID: "u-1",
			MessageID: "msg-1", Text: "hello world", Status: workspaceagent.TurnQueued, Revision: 1,
			Model:     workspaceagent.ModelLock{LogicalModel: "claude", ProviderID: "anthropic", ModelID: "claude-sonnet"},
			CreatedAt: now, UpdatedAt: now,
		},
		Job: workspaceagent.Job{
			RunID: "run-1", TurnID: "turn-1", WorkspaceID: "ws-1", UserID: "u-1",
			IdempotencyKey: "idem-1", State: workspaceagent.JobQueued, AcceptedAt: now, UpdatedAt: now,
		},
		InitialEvent: workspaceagent.Event{
			Cursor: 1, TurnID: "turn-1", Sequence: 1, Type: workspaceagent.EventTurnAccepted,
			Data: json.RawMessage(`{"status":"queued"}`), OccurredAt: now,
		},
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var dst api.Accept
		if err := workspaceagent.ConvertLocal(req, &dst); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkConvertLocalEventSlice(b *testing.B) {
	now := time.Now().UTC()
	events := make([]workspaceagent.Event, 64)
	for i := range events {
		events[i] = workspaceagent.Event{
			Cursor: uint64(i + 1), TurnID: "turn-1", Sequence: uint64(i + 1),
			Type: workspaceagent.EventToolActivity, Data: json.RawMessage(`{"chunk":"delta"}`), OccurredAt: now,
		}
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var dst []api.Event
		if err := workspaceagent.ConvertLocal(events, &dst); err != nil {
			b.Fatal(err)
		}
	}
}
