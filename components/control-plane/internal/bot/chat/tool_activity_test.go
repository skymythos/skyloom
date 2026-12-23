package workspaceagent_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

type toolActivityRuntime struct{}

func (toolActivityRuntime) Run(ctx context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	if request.Observer == nil {
		return agentruntime.RuntimeResult{}, errors.New("missing activity observer")
	}
	var group sync.WaitGroup
	for i := 0; i < 4; i++ {
		group.Add(1)
		go func(i int) {
			defer group.Done()
			started := time.Now().Add(-time.Second)
			call := agentruntime.RuntimeCallObservation{Kind: agentruntime.RuntimeCallTool, Phase: agentruntime.RuntimeCallStarted, CallID: fmt.Sprintf("call-%d", i), ToolName: "query_workspace", StartedAt: started, Content: &agentruntime.RuntimeCallContent{Input: []agentruntime.RuntimeContentItem{{Body: "secret-raw-input"}}, Output: []agentruntime.RuntimeContentItem{{Body: "secret-raw-output"}}}, Err: errors.New("secret-error")}
			request.Observer.ObserveRuntimeCall(ctx, call)
			call.Phase = agentruntime.RuntimeCallCompleted
			if i == 3 {
				call.Phase = agentruntime.RuntimeCallFailed
			}
			call.EndedAt = started.Add(time.Second)
			request.Observer.ObserveRuntimeCall(ctx, call)
		}(i)
	}
	group.Wait()
	return agentruntime.RuntimeResult{Text: "已核对工具结果。"}, nil
}

func TestAssistantToolActivityPersistsConcurrentCallsWithoutTelemetryOrContent(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{ConversationType: workspaceagent.ConversationTypeAssistantChat, WorkspaceID: "workspace-a", UserID: "user-a", Text: "查询", IdempotencyKey: "activity", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{Repository: repository, Runtime: toolActivityRuntime{}, Principals: workerPrincipalResolver{principal: identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}}, PersonalMemory: workerSnapshotReader{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}}, Models: workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: "https://gateway.invalid/v1", APIKey: "secret", Model: "test"}}, WorkerID: "activity-worker", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if processed, err := worker.ProcessOne(t.Context()); !processed || err != nil {
		t.Fatalf("worker: %v %v", processed, err)
	}
	detail, err := repository.GetConversation(t.Context(), "user-a", "workspace-a", accepted.Turn.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, event := range detail.Events {
		if event.Type != workspaceagent.EventToolActivity {
			continue
		}
		count++
		if strings.Contains(string(event.Data), "secret") || strings.Contains(string(event.Data), "Content") {
			t.Fatalf("private content leaked: %s", event.Data)
		}
	}
	if count != 8 {
		t.Fatalf("events=%d", count)
	}
	if detail.Turns[0].Status != workspaceagent.TurnSucceeded {
		t.Fatalf("final revision not preserved: %+v", detail.Turns)
	}
}

type rejectedActivityRepository struct{ writes int }

func (r *rejectedActivityRepository) AppendToolActivity(context.Context, workspaceagent.Lease, workspaceagent.Event) error {
	r.writes++
	return workspaceagent.ErrLeaseLost
}
func TestToolActivityWriteFailureDoesNotCancelExecutionOrRetry(t *testing.T) {
	repository := &rejectedActivityRepository{}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	observer := workspaceagent.NewToolActivityObserverForTest(workspaceagent.TestToolActivityObserver{Writer: repository})
	call := agentruntime.RuntimeCallObservation{Kind: agentruntime.RuntimeCallTool, Phase: agentruntime.RuntimeCallCompleted, CallID: "call", ToolName: "query"}
	observer.ObserveRuntimeCall(ctx, call)
	observer.ObserveRuntimeCall(ctx, call)
	if ctx.Err() != nil || repository.writes != 1 {
		t.Fatalf("cancel=%v writes=%d", ctx.Err(), repository.writes)
	}
}

func TestPostgresToolActivityDoesNotMutateExecutionRevision(t *testing.T) {
	repository, pool, workspaceID, userID := newPostgresFixture(t, "tool-activity")
	service, _ := workspaceagent.New(repository)
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{ConversationType: workspaceagent.ConversationTypeAssistantChat, WorkspaceID: workspaceID, UserID: userID, Text: "query", IdempotencyKey: "tool-activity", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "activity", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	lease, _, err = repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}})
	if err != nil {
		t.Fatal(err)
	}
	revision := lease.Turn.Revision

	for _, field := range []string{"input", "output", "error", "extra"} {
		payload := []byte(fmt.Sprintf(`{"callId":"c","toolName":"query","status":"completed","%s":"private"}`, field))
		if err := repository.AppendToolActivity(t.Context(), lease, workspaceagent.Event{Type: workspaceagent.EventToolActivity, Data: payload}); !errors.Is(err, workspaceagent.ErrInvalid) {
			t.Fatalf("private field accepted: %v", err)
		}
	}
	// 模拟 Cancel 已持 Turn 锁：活动必须立即退出，不能持 Job 锁等待 Turn。
	tx, err := pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context())
	if _, err = tx.Exec(t.Context(), `SELECT id FROM workspace_agent_turns WHERE id=$1 FOR UPDATE`, lease.Turn.ID); err != nil {
		t.Fatal(err)
	}
	probeCtx, cancel := context.WithTimeout(t.Context(), time.Second)
	probeErr := repository.AppendToolActivity(probeCtx, lease, workspaceagent.Event{Type: workspaceagent.EventToolActivity, Data: []byte(`{"callId":"probe","toolName":"query","status":"running"}`)})
	if probeErr == nil || probeCtx.Err() != nil {
		t.Fatalf("activity waited on cancellation lock: %v", probeErr)
	}
	cancel()
	if err = tx.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	var group sync.WaitGroup
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			errs <- repository.AppendToolActivity(t.Context(), lease, workspaceagent.Event{Type: workspaceagent.EventToolActivity, Data: []byte(`{"callId":"query","toolName":"query_workspace","status":"completed"}`)})
		}()
	}
	group.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	completed, last, err := repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Complete, ExpectedRevision: revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnSucceeded}, AssistantMessage: &workspaceagent.Message{ID: "activity-message-" + accepted.Turn.ID, Role: "assistant", Text: "done", CreatedAt: time.Now().UTC()}})
	if err != nil {
		t.Fatal(err)
	}
	if completed.Turn.Revision != revision+1 || last.Sequence != 7 {
		t.Fatalf("revision=%d sequence=%d", completed.Turn.Revision, last.Sequence)
	}
	if err := repository.AppendToolActivity(t.Context(), lease, workspaceagent.Event{Type: workspaceagent.EventToolActivity, Data: []byte(`{"callId":"query","toolName":"query_workspace","status":"completed"}`)}); !errors.Is(err, workspaceagent.ErrLeaseLost) {
		t.Fatalf("stale lease write=%v", err)
	}
}

type failedToolEventStore struct{ *chattest.MemoryRepository }

func (r *failedToolEventStore) AppendToolActivity(context.Context, workspaceagent.Lease, workspaceagent.Event) error {
	return errors.New("temporary event store failure")
}
func TestToolEventStoreFailurePreservesSuccessfulAssistantTurn(t *testing.T) {
	repository := &failedToolEventStore{chattest.NewMemoryRepository()}
	service, _ := workspaceagent.New(repository)
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{ConversationType: workspaceagent.ConversationTypeAssistantChat, WorkspaceID: "workspace-a", UserID: "user-a", Text: "query", IdempotencyKey: "activity-failure", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{Repository: repository, Runtime: toolActivityRuntime{}, Principals: workerPrincipalResolver{principal: identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}}, PersonalMemory: workerSnapshotReader{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}}, Models: workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: "https://gateway.invalid/v1", APIKey: "secret", Model: "test"}}, WorkerID: "activity-worker", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if processed, err := worker.ProcessOne(t.Context()); !processed || err != nil {
		t.Fatalf("worker: %v %v", processed, err)
	}
	detail, err := repository.GetConversation(t.Context(), "user-a", "workspace-a", accepted.Turn.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Turns[0].Status != workspaceagent.TurnSucceeded || len(detail.Messages) != 2 {
		t.Fatalf("activity failure changed result: %+v", detail.Turns)
	}
}

func TestToolActivityRepositoryRejectsPrivateAndMalformedFields(t *testing.T) {
	for _, payload := range []string{
		`{"callId":"c","toolName":"query","status":"completed","input":"secret"}`,
		`{"callId":"c","toolName":"query","status":"completed","output":"secret"}`,
		`{"callId":"c","toolName":"query","status":"completed","error":"secret"}`,
		`{"callId":"c","toolName":"query","status":"completed","extra":true}`,
		`{"callId":"c","toolName":"query","status":"invented"}`,
		`{"callId":"c","toolName":"query","status":"completed","durationMs":-1}`,
		`{"callId":"","toolName":"query","status":"completed"}`,
	} {
		event := workspaceagent.Event{Type: workspaceagent.EventToolActivity, Data: []byte(payload)}
		if err := chattest.NewMemoryRepository().AppendToolActivity(t.Context(), workspaceagent.Lease{}, event); !errors.Is(err, workspaceagent.ErrInvalid) {
			t.Errorf("Memory accepted payload: %v", err)
		}
		if err := (&workspaceagent.PostgresRepository{}).AppendToolActivity(t.Context(), workspaceagent.Lease{}, event); !errors.Is(err, workspaceagent.ErrInvalid) {
			t.Errorf("Postgres accepted payload: %v", err)
		}
		if workspaceagent.ValidToolActivityForTest(event) {
			t.Errorf("payload passed strict schema")
		}
	}
}
