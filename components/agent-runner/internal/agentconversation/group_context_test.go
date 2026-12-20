package agentconversation

import (
	"context"
	"encoding/json"
	"net"
	"sync/atomic"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
)

type countingGroupExecutor struct{ calls atomic.Int32 }

func (e *countingGroupExecutor) Run(context.Context, native.RunRequest, func(native.Event) error) error {
	e.calls.Add(1)
	return nil
}
func (*countingGroupExecutor) Permission(context.Context, native.PermissionResponse) error {
	return nil
}

// TestGroupContextRPC 按真实 gRPC owner/generation 认证应用 SQLite；广播/重放不能触发 Executor。
func TestGroupContextRPC(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	conversation := api.Conversation{ID: "group-conv", UserID: "owner", WorkspaceID: "ws", Type: "agent_session", AgentBotID: "assistant", AgentBotRevision: 1, Title: "群讨论", RuntimeID: "codex", ActionMode: "automatic", ActionModeRevision: 1, EnvironmentGeneration: 7}
	if _, e := store.Prepare(t.Context(), conversation); e != nil {
		t.Fatal(e)
	}
	executor := &countingGroupExecutor{}
	server, e := NewServer(t.Context(), store, 7, executor)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(server.Close)
	listener, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	rpc := grpc.NewServer()
	api.Register(rpc, server)
	go func() { _ = rpc.Serve(listener) }()
	t.Cleanup(rpc.Stop)
	conn, e := grpc.NewClient(listener.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if e != nil {
		t.Fatal(e)
	}
	defer conn.Close()
	ctx := metadata.NewOutgoingContext(t.Context(), metadata.Pairs("x-fusion-user-id", "owner", "x-fusion-runtime-generation", "7"))
	snap := gc.Snapshot{GroupChatID: "group", TopicID: "topic", Generation: "log-opaque", AudienceRevision: 1, ProjectionScope: "public", HistoryFrom: 1, CutoffSeq: 1, Messages: []gc.Event{{MessageID: "m", Seq: 1, Revision: 1, Text: "共享正文", Digest: gc.Digest([]byte("共享正文"))}}}
	snap.Digest = gc.SnapshotDigest(snap)
	snap.SnapshotID = snap.Digest
	q := api.Request{Operation: "group-context.apply", WorkspaceID: "ws", ConversationID: "group-conv", GroupContext: &api.GroupContextOperation{Binding: gc.Binding{OwnerID: "owner", ConsumerID: "group-conv", RuntimeGeneration: "7"}, Snapshot: &snap}}
	for i := 0; i < 2; i++ {
		response, err := api.Call(ctx, conn, q)
		if err != nil || response.Error != "" {
			t.Fatalf("apply RPC: %+v %v", response, err)
		}
		var ack gc.Ack
		if json.Unmarshal(response.Data, &ack) != nil || ack.AppliedSeq != 1 || ack.Digest != snap.Digest {
			t.Fatalf("invalid persistent ACK: %+v", ack)
		}
	}
	q.Operation = "group-context.freeze"
	q.TurnID = "turn"
	q.GroupContext.SnapshotID = snap.SnapshotID
	response, e := api.Call(ctx, conn, q)
	if e != nil || response.Error != "" {
		t.Fatalf("freeze RPC: %+v %v", response, e)
	}
	wrong := metadata.NewOutgoingContext(t.Context(), metadata.Pairs("x-fusion-user-id", "bob", "x-fusion-runtime-generation", "7"))
	if _, e = api.Call(wrong, conn, q); e == nil {
		t.Fatal("wrong owner accepted")
	}
	q.WorkspaceID = "other"
	response, e = api.Call(ctx, conn, q)
	if e == nil && response.Error == "" {
		t.Fatal("wrong workspace accepted")
	}
	q.WorkspaceID = "ws"
	q.GroupContext.Binding.RuntimeGeneration = "6"
	response, e = api.Call(ctx, conn, q)
	if e == nil && response.Error == "" {
		t.Fatal("old binding accepted")
	}
	if executor.calls.Load() != 0 {
		t.Fatalf("sync launched %d turns", executor.calls.Load())
	}
}

func TestGroupAcceptFreezesActualTurnBeforeExecution(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	conversation := api.Conversation{ID: "group-work", UserID: "owner", WorkspaceID: "ws", Type: "agent_session", AgentBotID: "assistant", AgentBotRevision: 1, Title: "群执行", RuntimeID: "codex", ActionMode: "automatic", ActionModeRevision: 1, EnvironmentGeneration: 7}
	if _, e := store.Prepare(t.Context(), conversation); e != nil {
		t.Fatal(e)
	}
	executor := &countingGroupExecutor{}
	server, e := NewServer(t.Context(), store, 7, executor)
	if e != nil {
		t.Fatal(e)
	}
	defer server.Close()
	ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-fusion-user-id", "owner", "x-fusion-runtime-generation", "7"))
	snapshot := gc.Snapshot{GroupChatID: "group", TopicID: "topic", Generation: "log", AudienceRevision: 1, ProjectionScope: "public", HistoryFrom: 1, CutoffSeq: 1, Messages: []gc.Event{{MessageID: "message", Seq: 1, Revision: 1, Text: "only authorized public text", Digest: gc.Digest([]byte("only authorized public text"))}}}
	snapshot.Digest = gc.SnapshotDigest(snapshot)
	snapshot.SnapshotID = snapshot.Digest
	binding := gc.Binding{OwnerID: "owner", ConsumerID: conversation.ID, RuntimeGeneration: "7"}
	group := &api.GroupContextOperation{Binding: binding, SnapshotID: snapshot.SnapshotID, Snapshot: &snapshot}
	now := time.Now().UTC()
	accept := api.Accept{Conversation: conversation, Message: api.Message{ID: "actual-turn-message", ConversationID: conversation.ID, TurnID: "actual-turn", Role: "user", Text: "do work", CreatedAt: now}, Turn: api.Turn{ID: "actual-turn", ConversationID: conversation.ID, WorkspaceID: "ws", UserID: "owner", MessageID: "actual-turn-message", RequestSHA256: digest("group-execution"), Model: json.RawMessage(`{"modelId":"fixture"}`), CreatedAt: now}, Job: json.RawMessage(`{}`), InitialEvent: api.Event{Type: "turn.accepted", Data: json.RawMessage(`{}`)}}
	q := api.Request{Operation: "accept", WorkspaceID: "ws", IdempotencyKey: "group-command", Accept: &accept, GroupContext: group, Native: &native.RunRequest{WorkspaceID: "ws", ConversationID: conversation.ID, TurnID: "actual-turn", RuntimeID: "codex", RuntimeGeneration: 7, Model: native.Model{Protocol: "openai-responses", ModelID: "fixture"}, Prompt: "do work", ActionMode: "automatic", TimeoutSeconds: 10}}
	response, e := server.Call(ctx, &q)
	if e != nil || response.Error != "groupchat.waiting_context" {
		t.Fatalf("accept without Apply: %+v %v", response, e)
	}
	detail, e := store.Detail(t.Context(), "ws", conversation.ID)
	if e != nil || len(detail.Turns) != 0 {
		t.Fatal("unapplied context accepted a Turn")
	}
	apply := api.Request{Operation: "group-context.apply", WorkspaceID: "ws", ConversationID: conversation.ID, GroupContext: group}
	response, e = server.Call(ctx, &apply)
	if e != nil || response.Error != "" {
		t.Fatalf("apply: %+v %v", response, e)
	}
	response, e = server.Call(ctx, &q)
	if e != nil || response.Error != "" {
		t.Fatalf("accept with frozen snapshot: %+v %v", response, e)
	}
	frozen, e := server.groupContexts.Freeze(t.Context(), "actual-turn", binding, snapshot.SnapshotID)
	if e != nil || frozen.CutoffSeq != 1 {
		t.Fatalf("actual Turn not frozen: %+v %v", frozen, e)
	}
	newer := snapshot
	newer.CutoffSeq = 2
	newer.Digest = gc.SnapshotDigest(newer)
	newer.SnapshotID = newer.Digest
	apply.GroupContext = &api.GroupContextOperation{Binding: binding, Snapshot: &newer}
	response, e = server.Call(ctx, &apply)
	if e != nil || response.Error != "" {
		t.Fatalf("apply later context: %+v %v", response, e)
	}
	q.GroupContext = &api.GroupContextOperation{Binding: binding, SnapshotID: newer.SnapshotID}
	response, e = server.Call(ctx, &q)
	if e != nil || response.Error != "groupchat.conflict" {
		t.Fatalf("same Turn changed snapshot: %+v %v", response, e)
	}
	q.GroupContext = group
	response, e = server.Call(ctx, &q)
	if e != nil || response.Error != "" {
		t.Fatalf("same frozen retry: %+v %v", response, e)
	}
	testConvPollUntil(t, time.Second, time.Millisecond, func() bool {
		return executor.calls.Load() != 0
	}, func() {
		t.Fatalf("execution count=%d", executor.calls.Load())
	})
	if executor.calls.Load() != 1 {
		t.Fatalf("execution count=%d", executor.calls.Load())
	}
}
