package agentconversation

import (
	"context"
	"testing"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc/metadata"
)

// 未设整轮期限仍执行到用户明确停止；取消通过正式 RPC 传播到执行器。
func TestExecutionWithoutDeadlineCanBeCanceled(t *testing.T) {
	t.Parallel()
	store, server, _, request := restartFixture(t)
	executor := &deadlineExecutor{started: make(chan context.Context, 1)}
	server.executor = executor
	request.Native.TimeoutSeconds = 0
	startDeadlineTurn(t, store, server, request)
	var active context.Context
	select {
	case active = <-executor.started:
	case <-time.After(3 * time.Second):
		t.Fatal("unlimited turn did not start")
	}
	if deadline, ok := active.Deadline(); ok {
		t.Errorf("unlimited turn has deadline %s", deadline)
	}
	detail, err := store.Detail(t.Context(), "workspace", "restart")
	if err != nil {
		t.Fatal(err)
	}
	ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-fusion-user-id", store.owner, "x-fusion-runtime-generation", "7"))
	reply, err := server.Call(ctx, &api.Request{Operation: "cancel", WorkspaceID: "workspace", ConversationID: "restart", TurnID: request.TurnID, ExpectedRevision: detail.Turns[0].Revision})
	if err != nil || reply.Error != "" {
		t.Fatalf("cancel: %v %v", reply, err)
	}
	select {
	case <-active.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("manual cancellation did not stop unlimited execution")
	}
	server.Close()
	assertDeadlineTurn(t, store, request.TurnID, "canceled", "")
}

func TestAcceptAllowsUnsetExecutionDeadline(t *testing.T) {
	t.Parallel()
	store, server, executor, request := restartFixture(t)
	fresh := fixture("fresh-unlimited")
	request.Operation, request.IdempotencyKey, request.Accept = "accept", "fresh-unlimited", &fresh
	request.ConversationID, request.TurnID = fresh.Conversation.ID, fresh.Turn.ID
	request.Native.ConversationID, request.Native.TurnID = fresh.Conversation.ID, fresh.Turn.ID
	request.Native.TimeoutSeconds = 0
	ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-fusion-user-id", store.owner, "x-fusion-runtime-generation", "7"))
	reply, err := server.Call(ctx, &request)
	if err != nil || reply.Error != "" {
		t.Fatalf("accept unlimited turn: %v %v", reply, err)
	}
	select {
	case delivered := <-executor.delivered:
		if delivered.TurnID != fresh.Turn.ID || delivered.TimeoutSeconds != 0 {
			t.Fatalf("fresh acceptance did not preserve unlimited execution: %+v", delivered)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("fresh unlimited acceptance did not launch execution")
	}
}
