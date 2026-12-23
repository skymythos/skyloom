package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestAssistantThreadDiagnosisUsesAuthorizedRunnerOperation(t *testing.T) {
	calls := 0
	repository := &projectRuntimeRepository{MemoryRepository: chattest.NewMemoryRepository(), call: func(_ context.Context, q api.Request) (json.RawMessage, error) {
		calls++
		if q.Operation != api.ThreadDiagnosticOperation || q.WorkspaceID != "workspace-a" || q.ConversationID != "thread-a" {
			t.Fatalf("unexpected operation: %+v", q)
		}
		return json.Marshal(api.ThreadDiagnostic{ID: q.ConversationID, ExecutionState: "failed"})
	}}
	app := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: workspaceagent.NewServiceForTest(workspaceagent.TestService{Repository: repository})})
	p := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	q := api.Request{Operation: api.ThreadDiagnosticOperation, WorkspaceID: "workspace-a", ConversationID: "thread-a"}
	raw, err := app.ProjectOperation(t.Context(), p, q)
	if err != nil || calls != 1 || !json.Valid(raw) {
		t.Fatalf("diagnosis was not forwarded: %s %v calls=%d", raw, err, calls)
	}
	q.WorkspaceID = "other"
	if _, err = app.ProjectOperation(t.Context(), p, q); !errors.Is(err, workspaceagent.ErrForbidden) || calls != 1 {
		t.Fatalf("cross-workspace diagnosis reached Runner: %v calls=%d", err, calls)
	}
}
