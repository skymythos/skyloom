package remotetask

import (
	"context"
	"errors"
	"testing"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestSessionMessageAuthorizesActorBeforeSending(t *testing.T) {
	record := validV1PersistedRecord()
	runner := &modelMessageRunner{}
	taskRoute := &route{workspaceID: record.WorkspaceID, runner: runner}
	manager := &Manager{routes: map[string]*route{record.TaskID: taskRoute}, records: map[string]persistedRecord{record.TaskID: record}, authorizeCreation: allowTaskCreationForTest, modelPolicies: allowTaskModelsForTest{}}
	send := func(user string) error {
		ctx := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: user, WorkspaceIDs: []string{record.WorkspaceID}})
		return manager.QueueMessage(ctx, record.WorkspaceID, record.TaskID, "code", "继续当前上下文")
	}
	if err := send("other"); !errors.Is(err, taskpolicy.ErrForbidden) {
		t.Fatalf("wrong owner: %v", err)
	}
	manager.authorizeCreation = func(context.Context, CreateRequest) (context.Context, error) { return nil, taskpolicy.ErrForbidden }
	if err := send(record.Request.CreatedByUserID); !errors.Is(err, taskpolicy.ErrForbidden) {
		t.Fatalf("revoked access: %v", err)
	}
	if len(runner.commands) != 0 {
		t.Fatal("rejected message reached runner")
	}
	manager.authorizeCreation = allowTaskCreationForTest
	if err := send(record.Request.CreatedByUserID); err != nil {
		t.Fatal(err)
	}
	if len(runner.commands) != 1 {
		t.Fatal("expected one message")
	}
	command := runner.commands[0]
	message, ok := command.Command.(runnerport.SendMessageCommand)
	if !ok || message.Message != "继续当前上下文" || message.WorkNodeID != "code" || command.RequestedByUserID != record.Request.CreatedByUserID {
		t.Fatalf("unexpected command: %#v", command)
	}
	taskRoute.archived = true
	if err := send(record.Request.CreatedByUserID); !errors.Is(err, taskcontract.ErrSessionContinuationUnavailable) {
		t.Fatalf("archived runtime: %v", err)
	}
	if len(runner.commands) != 1 {
		t.Fatal("archived message reached runner")
	}
}
