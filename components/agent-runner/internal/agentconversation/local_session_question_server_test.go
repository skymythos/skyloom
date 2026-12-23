package agentconversation

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
	"google.golang.org/grpc/metadata"
)

type sessionShutdownExecutor struct {
	started chan native.RunRequest
	exited  chan struct{}
}

func (e *sessionShutdownExecutor) Run(ctx context.Context, request native.RunRequest, _ func(native.Event) error) error {
	e.started <- request
	<-ctx.Done()
	close(e.exited)
	return ctx.Err()
}
func (*sessionShutdownExecutor) Permission(context.Context, native.PermissionResponse) error {
	return nil
}

func startSessionQuestionServer(t *testing.T, probe *interactionProbe) (*Store, *Server, native.RunRequest, *sessionShutdownExecutor) {
	t.Helper()
	store := openTest(t)
	executor := &sessionShutdownExecutor{started: make(chan native.RunRequest, 1), exited: make(chan struct{})}
	server, err := NewServer(t.Context(), store, 7, executor)
	if err != nil {
		t.Fatal(err)
	}
	input := fixture("question-server")
	request := native.RunRequest{WorkspaceID: input.Conversation.WorkspaceID, ConversationID: input.Conversation.ID, TurnID: input.Turn.ID, RuntimeID: "codex", RuntimeGeneration: 7, ActionMode: "automatic", Prompt: "question", SessionTools: &native.SessionTools{Version: 1, Tools: []string{native.SessionToolAskUser}, Authorization: sessionGateAuthorization(t, probe)}}
	ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-fusion-user-id", "owner", "x-fusion-runtime-generation", "7"))
	response, err := server.Call(ctx, &api.Request{Operation: "accept", WorkspaceID: request.WorkspaceID, IdempotencyKey: "server-question", Accept: &input, Native: &request})
	if err != nil || response.Error != "" {
		t.Fatalf("accept: %+v %v", response, err)
	}
	select {
	case request = <-executor.started:
	case <-time.After(5 * time.Second):
		t.Fatal("native not started")
	}
	return store, server, request, executor
}

func TestServerCloseWaitsForQuestionRelease(t *testing.T) {
	t.Parallel()
	probe := &interactionProbe{releaseStarted: make(chan struct{}), releaseContinue: make(chan struct{})}
	var once sync.Once
	unblock := func() { once.Do(func() { close(probe.releaseContinue) }) }
	defer unblock()
	store, server, run, _ := startSessionQuestionServer(t, probe)
	client := sessionToolClient(t, run.MCPServers[0])
	result := make(chan questionCall, 1)
	go func() { value, err := askLocalQuestion(t.Context(), client); result <- questionCall{value, err} }()
	pending := pendingLocalQuestion(t, store, run)
	closed := make(chan struct{})
	go func() { server.Close(); close(closed) }()
	select {
	case <-probe.releaseStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("release did not start")
	}
	select {
	case <-closed:
		t.Fatal("Server.Close returned before handler cleanup")
	default:
	}
	unblock()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("Server.Close blocked after release")
	}
	saved, err := store.GetQuestion(t.Context(), run.WorkspaceID, run.ConversationID, pending.ID)
	if err != nil || saved.WaitState != uq.WaitInterrupted {
		t.Fatalf("cleanup missing: %+v %v", saved, err)
	}
}

func TestReleaseFailureStopsNativeAndPersistsFailure(t *testing.T) {
	t.Parallel()
	probe := &interactionProbe{rejectRelease: true}
	store, server, run, executor := startSessionQuestionServer(t, probe)
	defer server.Close()
	client := sessionToolClient(t, run.MCPServers[0])
	result := make(chan questionCall, 1)
	go func() { value, err := askLocalQuestion(t.Context(), client); result <- questionCall{value, err} }()
	pending := pendingLocalQuestion(t, store, run)
	_, err := store.RespondQuestion(t.Context(), run.WorkspaceID, run.ConversationID, uq.RespondRequest{QuestionID: pending.ID, Action: uq.ActionAccept, Answers: json.RawMessage(`{"choice":"a"}`), ExpectedRevision: pending.Revision, IdempotencyKey: "server-answer"})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-executor.exited:
	case <-time.After(5 * time.Second):
		t.Fatal("native execution not cancelled")
	}
	select {
	case got := <-result:
		if got.err == nil && got.result != nil && !got.result.IsError {
			t.Fatal("release failure reported success")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("question did not finish")
	}
	if err = server.WaitTurnStopped(t.Context(), run.TurnID); err != nil {
		t.Fatal(err)
	}
	detail, err := store.Detail(t.Context(), run.WorkspaceID, run.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Turns) != 1 || detail.Turns[0].Status != "failed" || detail.Turns[0].FailureCode != "session_interaction_release_failed" {
		t.Fatalf("wrong terminal state: %+v", detail.Turns)
	}
	if err = store.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	detail, err = store.Detail(t.Context(), run.WorkspaceID, run.ConversationID)
	if err != nil || detail.Turns[0].FailureCode != "session_interaction_release_failed" {
		t.Fatalf("recovery changed failure: %+v %v", detail, err)
	}
}
