package workspaceagent_test

import (
	"encoding/json"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// 后续已消费输入可以更新当前工具来源，但不能撤销已登记派发的冻结来源。
func TestRunnerDispatchSourceSurvivesLaterMainInput(t *testing.T) {
	f, _, q := newDispatchFixture(t)
	frozen := deliveredSourceMessage("frozen", f.turn.ID, api.MainInputDelivered)
	later := deliveredSourceMessage("later", f.turn.ID, api.MainInputDelivered)
	frozen.ConversationID, later.ConversationID = q.ParentConversationID, q.ParentConversationID
	f.repo.Mu.Lock()
	f.repo.Messages[frozen.ID], f.repo.Messages[later.ID] = frozen, later
	f.repo.Mu.Unlock()
	record := api.ProjectDispatchRecord{SourceTurn: f.turn.ID, SourceMessageID: frozen.ID,
		Operation: api.ProjectDispatchOperation{ProjectDispatchRequest: api.ProjectDispatchRequest{WorkspaceID: q.WorkspaceID, ParentConversationID: q.ParentConversationID}}}
	current := f.turn
	current.MessageID, current.Text = later.ID, later.Text
	got, err := f.app.FrozenRunnerDispatchSourceForTest(t.Context(), f.principal, record, current)
	if err != nil || got.MessageID != frozen.ID || got.Text != frozen.Text {
		t.Fatalf("frozen source replaced by later input: %+v %v", got, err)
	}
	record.SourceMessageID = f.turn.MessageID
	if got, err = f.app.FrozenRunnerDispatchSourceForTest(t.Context(), f.principal, record, current); err != nil || got.MessageID != f.turn.MessageID || got.Text != "开始" {
		t.Fatalf("original source invalidated: %+v %v", got, err)
	}
	record.SourceMessageID = frozen.ID
	frozen.MainInput.State = api.MainInputAccepted
	f.repo.Mu.Lock()
	f.repo.Messages[frozen.ID] = frozen
	f.repo.Mu.Unlock()
	if _, err = f.app.FrozenRunnerDispatchSourceForTest(t.Context(), f.principal, record, current); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("unconsumed input authorized: %v", err)
	}
}

func TestRunnerDispatchRegistrationFingerprintSurvivesJSONBOrdering(t *testing.T) {
	record := api.ProjectDispatchRecord{SourceTurn: "source", SubmitKey: "submit", Target: json.RawMessage(`{"ownerId":"owner","kind":"cloud","generation":2}`)}
	want := workspaceagent.RegistrationFingerprint(record)
	record.Target = json.RawMessage(`{"generation":2,"kind":"cloud","ownerId":"owner"}`)
	if want == "" || workspaceagent.RegistrationFingerprint(record) != want {
		t.Fatal("JSON key ordering changed immutable authorization identity")
	}
	record.Target = json.RawMessage(`{"generation":3,"kind":"cloud","ownerId":"owner"}`)
	if workspaceagent.RegistrationFingerprint(record) == want {
		t.Fatal("target generation change retained authorization identity")
	}
}

func TestLocalDispatchStopRechecksWorkspaceMaximumMode(t *testing.T) {
	f := newThreadToolFixture(t)
	f.app.UseToolPolicy(&mutableAgentToolPolicy{allowed: true})
	modes, err := workspaceagent.NewActionModeService(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	w := workspaceagent.NewWorkerForTest(workspaceagent.TestWorker{Config: workspaceagent.WorkerConfig{ProjectTools: f.app, ActionModes: modes}})
	scope := workspaceagent.SessionAuthorizationScopeForTest(workspaceagent.TestSessionAuthorizationScope{Run: native.RunRequest{WorkspaceID: "workspace-a"}})
	if err = w.AuthorizeLocalProjectToolForTest(t.Context(), scope, native.SessionToolProjectThreadDispatchStop); err != nil {
		t.Fatalf("full_auto stop denied: %v", err)
	}
	if _, err = f.repo.UpdateWorkspaceActionMode(t.Context(), scope.RunForTest().WorkspaceID, workspaceagent.ActionModeConfirmEach, 0); err != nil {
		t.Fatal(err)
	}
	if err = w.AuthorizeLocalProjectToolForTest(t.Context(), scope, native.SessionToolProjectThreadDispatchStop); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("stop bypassed tightened workspace policy: %v", err)
	}
	if err = w.AuthorizeLocalProjectToolForTest(t.Context(), scope, native.SessionToolProjectThreadDispatchGet); err != nil {
		t.Fatalf("query denied by mutation policy: %v", err)
	}
}
