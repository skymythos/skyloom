package agentconversation

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc/metadata"
)

func TestRPCRetryRunsAgainstOriginalUserMessage(t *testing.T) {
	store := openTest(t)
	source, _, err := store.Accept(t.Context(), fixture("rpc-source"), "source")
	if err != nil {
		t.Fatal(err)
	}
	if err = store.FailInterrupted(t.Context(), "workspace", source.Conversation.ID, source.Turn.ID); err != nil {
		t.Fatal(err)
	}
	executor := &blockingExecutor{started: make(chan struct{}), release: make(chan struct{})}
	server, err := NewServer(context.Background(), store, 7, executor)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	q := retryFixture(source, "rpc-retry")
	request := api.Request{Operation: "accept", WorkspaceID: "workspace", IdempotencyKey: "retry", Accept: &q, Native: &native.RunRequest{WorkspaceID: "workspace", ConversationID: source.Conversation.ID, TurnID: q.Turn.ID, RuntimeID: "codex", RuntimeGeneration: 7, TimeoutSeconds: 10, Prompt: source.Message.Text}}
	ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-fusion-user-id", "owner", "x-fusion-runtime-generation", "7"))
	response, err := server.Call(ctx, &request)
	if err != nil || response.Error != "" {
		t.Fatalf("retry: %v %v", response, err)
	}
	var accepted api.Acceptance
	if err = json.Unmarshal(response.Data, &accepted); err != nil {
		t.Fatal(err)
	}
	if accepted.Message.ID != source.Message.ID || accepted.Turn.MessageID != source.Message.ID {
		t.Fatal("RPC returned a duplicate user message")
	}
	select {
	case <-executor.started:
	case <-time.After(time.Second):
		t.Fatal("retry did not execute")
	}
	close(executor.release)
	testConvPollUntil(t, 3*time.Second, 10*time.Millisecond, func() bool {
		detail, err := store.Detail(t.Context(), "workspace", source.Conversation.ID)
		if err != nil {
			t.Fatal(err)
		}
		if detail.Turns[len(detail.Turns)-1].Status == "succeeded" {
			users := 0
			for _, m := range detail.Messages {
				if m.Role == "user" {
					users++
				}
			}
			if users != 1 || len(detail.Turns) != 2 {
				t.Fatalf("users=%d turns=%d", users, len(detail.Turns))
			}
			return true
		}
		return false
	}, func() {
		t.Fatal("retry did not complete")
	})
}

func TestQueuedRetryCannotRewriteOriginalInput(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	source, _, err := store.Accept(t.Context(), fixture("edit-source"), "source")
	if err != nil {
		t.Fatal(err)
	}
	if err = store.FailInterrupted(t.Context(), "workspace", source.Conversation.ID, source.Turn.ID); err != nil {
		t.Fatal(err)
	}
	retry, _, err := store.Accept(t.Context(), retryFixture(source, "edit-retry"), "retry")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.EditQueued(t.Context(), "workspace", source.Conversation.ID, retry.Turn.ID, "changed", retry.Turn.Revision); err != ErrConflict {
		t.Fatalf("edit retry: %v", err)
	}
	detail, err := store.Detail(t.Context(), "workspace", source.Conversation.ID)
	if err != nil || detail.Messages[0].Text != source.Message.Text {
		t.Fatal("original input was changed", err)
	}
}
