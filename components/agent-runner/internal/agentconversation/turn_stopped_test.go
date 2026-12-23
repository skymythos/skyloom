package agentconversation

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type turnDrainExecutor struct {
	started  chan string
	canceled chan string
	release  chan struct{}
	once     sync.Once
}

func (e *turnDrainExecutor) Run(ctx context.Context, request native.RunRequest, _ func(native.Event) error) error {
	e.started <- request.TurnID
	<-ctx.Done()
	e.canceled <- request.TurnID
	<-e.release
	return ctx.Err()
}

func (*turnDrainExecutor) Permission(context.Context, native.PermissionResponse) error { return nil }

func (e *turnDrainExecutor) unblock() { e.once.Do(func() { close(e.release) }) }

func openTurnDrain(t *testing.T) (*projectGRPCFixture, *turnDrainExecutor, api.Conversation) {
	t.Helper()
	executor := &turnDrainExecutor{started: make(chan string, 8), canceled: make(chan string, 8), release: make(chan struct{})}
	fixture := openProjectGRPCFixture(t, executor)
	t.Cleanup(executor.unblock)
	conversation := grpcPrepareConversation(t, fixture, "", "drain-conversation")
	grpcAcceptTurn(t, fixture, conversation, "drain-turn")
	select {
	case id := <-executor.started:
		if id != "drain-turn" {
			t.Fatalf("started %q", id)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("executor did not start")
	}
	return fixture, executor, conversation
}

func cancelDrainTurn(t *testing.T, fixture *projectGRPCFixture, conversationID, turnID string) {
	t.Helper()
	detail, err := fixture.store.Detail(t.Context(), "workspace", conversationID)
	if err != nil {
		t.Fatal(err)
	}
	for _, turn := range detail.Turns {
		if turn.ID == turnID {
			fixture.call(t, api.Request{Operation: "cancel", WorkspaceID: "workspace", ConversationID: conversationID, TurnID: turnID, ExpectedRevision: turn.Revision}, nil)
			return
		}
	}
	t.Fatal("turn not found")
}

func turnStopRequest(conversationID, turnID string) api.Request {
	return api.Request{Operation: api.OperationTurnWaitStopped, WorkspaceID: "workspace", ConversationID: conversationID, TurnID: turnID}
}

func requireTurnStopped(t *testing.T, response api.Response, request api.Request, expected string) {
	t.Helper()
	var proof api.TurnStopped
	if response.Error != "" || json.Unmarshal(response.Data, &proof) != nil {
		t.Fatalf("stop response=%+v", response)
	}
	if !proof.Stopped || proof.Status != expected || proof.RuntimeGeneration != 7 || proof.WorkspaceID != request.WorkspaceID || proof.ConversationID != request.ConversationID || proof.TurnID != request.TurnID {
		t.Fatalf("unbound proof=%+v", proof)
	}
}

func TestTurnWaitStoppedRPCWaitsForExecutorCleanupAfterCancelACK(t *testing.T) {
	t.Parallel()
	fixture, executor, conversation := openTurnDrain(t)
	cancelDrainTurn(t, fixture, conversation.ID, "drain-turn")
	select {
	case <-executor.canceled:
	case <-time.After(3 * time.Second):
		t.Fatal("executor did not receive cancellation")
	}
	request := turnStopRequest(conversation.ID, "drain-turn")
	ctx, cancel := context.WithTimeout(fixture.ctx, 3*time.Second)
	defer cancel()
	type result struct {
		response api.Response
		err      error
	}
	done := make(chan result, 1)
	go func() {
		response, err := api.Call(ctx, fixture.client, request)
		done <- result{response: response, err: err}
	}()
	select {
	case got := <-done:
		t.Fatalf("cancel ACK released a live executor: %+v", got)
	case <-time.After(40 * time.Millisecond):
	}
	executor.unblock()
	got := <-done
	if got.err != nil {
		t.Fatal(got.err)
	}
	requireTurnStopped(t, got.response, request, "canceled")
	fixture.call(t, request, nil)
}

func TestCanceledRunRecordsStoppedWithoutWaitRPC(t *testing.T) {
	t.Parallel()
	fixture, executor, conversation := openTurnDrain(t)
	cancelDrainTurn(t, fixture, conversation.ID, "drain-turn")
	select {
	case <-executor.canceled:
	case <-time.After(3 * time.Second):
		t.Fatal("executor did not receive cancellation")
	}
	detail, err := fixture.store.Detail(t.Context(), "workspace", conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Turns[0].ExecutionStopped {
		t.Fatal("cancellation acknowledged before executor cleanup")
	}
	executor.unblock()
	testConvPollUntil(t, 3*time.Second, 5*time.Millisecond, func() bool {
		detail, err = fixture.store.Detail(t.Context(), "workspace", conversation.ID)
		if err != nil {
			t.Fatal(err)
		}
		if detail.Turns[0].ExecutionStopped {
			if detail.Turns[0].StoppedAt == nil {
				t.Fatal("stopped proof has no timestamp")
			}
			return true
		}
		return false
	}, func() {
		t.Fatal("run exit did not persist stopped proof")
	})
}

func TestTurnWaitStoppedRPCCancellationIsNotProof(t *testing.T) {
	t.Parallel()
	fixture, _, conversation := openTurnDrain(t)
	cancelDrainTurn(t, fixture, conversation.ID, "drain-turn")
	ctx, cancel := context.WithTimeout(fixture.ctx, 40*time.Millisecond)
	defer cancel()
	response, err := api.Call(ctx, fixture.client, turnStopRequest(conversation.ID, "drain-turn"))
	if status.Code(err) != codes.DeadlineExceeded || len(response.Data) != 0 {
		t.Fatalf("interrupted wait produced proof=%+v %v", response, err)
	}
	canceled, stop := context.WithCancel(t.Context())
	stop()
	if err = fixture.server.WaitTurnStopped(canceled, "never-started"); !errors.Is(err, context.Canceled) {
		t.Fatalf("already canceled context accepted=%v", err)
	}
}

func TestTurnWaitStoppedRPCQueuedCancelNeverEntersExecutor(t *testing.T) {
	t.Parallel()
	fixture, executor, conversation := openTurnDrain(t)
	grpcAcceptTurn(t, fixture, conversation, "queued-turn")
	waitProjectTurn(t, fixture.store, conversation.ID, "queued-turn", "queued")
	request := turnStopRequest(conversation.ID, "queued-turn")
	response, err := api.Call(fixture.ctx, fixture.client, request)
	if err != nil || response.Error != ErrConflict.Error() {
		t.Fatalf("queued turn accepted=%+v %v", response, err)
	}
	cancelDrainTurn(t, fixture, conversation.ID, "queued-turn")
	response, err = api.Call(fixture.ctx, fixture.client, request)
	if err != nil {
		t.Fatal(err)
	}
	requireTurnStopped(t, response, request, "canceled")
	cancelDrainTurn(t, fixture, conversation.ID, "drain-turn")
	executor.unblock()
	fixture.call(t, turnStopRequest(conversation.ID, "drain-turn"), nil)
	select {
	case id := <-executor.started:
		t.Fatalf("canceled queued turn entered executor: %s", id)
	default:
	}
}

func TestTurnWaitStoppedRPCRejectsOtherScopesAndNonterminalTurns(t *testing.T) {
	t.Parallel()
	fixture, _, conversation := openTurnDrain(t)
	other := grpcPrepareConversation(t, fixture, "", "other-conversation")
	base := turnStopRequest(conversation.ID, "drain-turn")
	for _, test := range []struct {
		name, workspace, conversation, turn, want string
	}{
		{"running", "workspace", conversation.ID, "drain-turn", ErrConflict.Error()},
		{"workspace", "foreign", conversation.ID, "drain-turn", ErrNotFound.Error()},
		{"conversation", "workspace", other.ID, "drain-turn", ErrNotFound.Error()},
		{"turn", "workspace", conversation.ID, "missing-turn", ErrNotFound.Error()},
		{"invalid-turn", "workspace", conversation.ID, "", ErrInvalid.Error()},
		{"invalid-conversation", "workspace", "", "drain-turn", ErrInvalid.Error()},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := base
			request.WorkspaceID, request.ConversationID, request.TurnID = test.workspace, test.conversation, test.turn
			response, err := api.Call(fixture.ctx, fixture.client, request)
			if err != nil || response.Error != test.want || len(response.Data) != 0 {
				t.Fatalf("scope accepted=%+v %v", response, err)
			}
		})
	}
	for _, pair := range [][2]string{{"other-owner", "7"}, {"owner", "8"}} {
		ctx := metadata.NewOutgoingContext(t.Context(), metadata.Pairs("x-fusion-user-id", pair[0], "x-fusion-runtime-generation", pair[1]))
		if _, err := api.Call(ctx, fixture.client, base); status.Code(err) != codes.PermissionDenied {
			t.Fatalf("owner/generation accepted=%v", err)
		}
	}
}

func TestTurnWaitStoppedRPCTerminalStatusesAndDependencyFailure(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"completed", "failed", "canceled"} {
		t.Run(kind, func(t *testing.T) {
			fixture := openProjectGRPCFixture(t, &memberContextExecutor{})
			input := fixtureAcceptanceForStop(t, fixture, kind)
			if kind == "canceled" {
				cancelDrainTurn(t, fixture, input.Conversation.ID, input.Turn.ID)
			} else if err := fixture.store.AppendNative(t.Context(), "workspace", input.Conversation.ID, input.Turn.ID, native.Event{Sequence: 1, Kind: kind, Text: "结果"}); err != nil {
				t.Fatal(err)
			}
			request := turnStopRequest(input.Conversation.ID, input.Turn.ID)
			response, err := api.Call(fixture.ctx, fixture.client, request)
			if err != nil {
				t.Fatal(err)
			}
			expected := kind
			if kind == "completed" {
				expected = "succeeded"
			}
			requireTurnStopped(t, response, request, expected)
			fixture.server.cancel()
			if _, err = api.Call(fixture.ctx, fixture.client, request); status.Code(err) != codes.Unavailable {
				t.Fatalf("stopping Runner produced proof=%v", err)
			}
			if err = fixture.store.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err = api.Call(fixture.ctx, fixture.client, request); status.Code(err) != codes.Unavailable {
				t.Fatalf("unavailable Store produced proof=%v", err)
			}
		})
	}
}

func fixtureAcceptanceForStop(t *testing.T, runner *projectGRPCFixture, id string) api.Accept {
	t.Helper()
	input := fixture(id)
	if _, _, err := runner.store.Accept(t.Context(), input, id); err != nil {
		t.Fatal(err)
	}
	if err := runner.store.Start(t.Context(), "workspace", input.Conversation.ID, input.Turn.ID); err != nil {
		t.Fatal(err)
	}
	return input
}
