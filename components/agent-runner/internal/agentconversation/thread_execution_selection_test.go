package agentconversation

import (
	"context"
	"errors"
	"strings"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestThreadExecutionSelectionIsIndependentAndDurable(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project, parent, _ := threadFixture(t, store)
	for _, runtimeID := range []string{"pi", "claude", "codex"} {
		q := threadCreateRequest(project, parent, "selected-"+runtimeID)
		model := &api.ThreadModelRef{GatewayID: "personal", Model: runtimeID + "-model"}
		q.Value = encode(api.ThreadCreate{ParentConversationID: parent.ID, Title: "独立执行", Objective: "验证绑定", RuntimeID: runtimeID, ModelRef: model})
		thread := createThreadFixture(t, store, q)
		child, err := store.Binding(t.Context(), project.WorkspaceID, thread.ID)
		if err != nil || child.RuntimeID != runtimeID || thread.RuntimeID != runtimeID || thread.ModelRef == nil || *thread.ModelRef != *model {
			t.Fatalf("runtime=%s thread=%+v child=%+v err=%v", runtimeID, thread, child, err)
		}
		input := threadAcceptance(t, store, thread, "first")
		input.Conversation.RuntimeID = "pi"
		if runtimeID == "pi" {
			input.Conversation.RuntimeID = "claude"
		}
		if _, _, err = store.Accept(t.Context(), input, "rebind-"+runtimeID); !errors.Is(err, ErrConflict) {
			t.Fatalf("runtime rebound: %v", err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(store.root, store.owner)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	for _, runtimeID := range []string{"pi", "claude", "codex"} {
		thread, err := reopened.Thread(t.Context(), project.WorkspaceID, "selected-"+runtimeID)
		if err != nil || thread.RuntimeID != runtimeID || thread.ModelRef == nil || thread.ModelRef.Model != runtimeID+"-model" {
			t.Fatalf("lost selection after restart: %+v %v", thread, err)
		}
	}
}

func TestThreadSelectionRejectsInvalidInputBeforeFilesystem(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project, parent, workspace := threadFixture(t, store)
	for index, input := range []api.ThreadCreate{
		{RuntimeID: "unknown"},
		{RuntimeID: " pi"},
		{ModelRef: &api.ThreadModelRef{Model: "model"}},
		{ModelRef: &api.ThreadModelRef{GatewayID: "personal"}},
		{ModelRef: &api.ThreadModelRef{GatewayID: "personal", Model: " model"}},
		{ModelRef: &api.ThreadModelRef{GatewayID: "personal", Model: strings.Repeat("m", 513)}},
		{ModelRef: &api.ThreadModelRef{GatewayID: "personal", Model: "model\n"}},
	} {
		input.ParentConversationID, input.Title, input.Objective = parent.ID, "标题", "目标"
		q := threadCreateRequest(project, parent, "invalid-selection")
		q.Value = encode(input)
		if _, err := store.ThreadOperation(t.Context(), q); !errors.Is(err, ErrInvalid) {
			t.Fatalf("case %d: %v", index, err)
		}
	}
	if workspace.prepares != 0 {
		t.Fatalf("invalid selection prepared workspace: %d", workspace.prepares)
	}
}

func TestThreadResumeRejectsReceiverWithoutOriginalCommand(t *testing.T) {
	t.Parallel()
	original := openTest(t)
	project, parent, _ := threadFixture(t, original)
	q := threadCreateRequest(project, parent, "switched-receiver")
	createThreadFixture(t, original, q)
	q.Operation = "project.thread.lookup"
	if _, err := original.ThreadOperation(t.Context(), q); err != nil {
		t.Fatal(err)
	}
	receiver := openTest(t)
	_, _, workspace := threadFixture(t, receiver)
	q.Operation = "project.thread.resume"
	if _, err := receiver.ThreadOperation(t.Context(), q); !errors.Is(err, ErrNotFound) {
		t.Fatalf("receiver accepted unregistered command: %v", err)
	}
	var inserted int
	err := receiver.db.QueryRowContext(t.Context(), `SELECT
		(SELECT count(*) FROM conversations WHERE id=?) +
		(SELECT count(*) FROM project_threads WHERE id=?) +
		(SELECT count(*) FROM project_commands WHERE key=?)`, q.ConversationID, q.ConversationID, q.IdempotencyKey).Scan(&inserted)
	if err != nil || inserted != 0 || workspace.prepares != 0 {
		t.Fatalf("resume created state: rows=%d prepares=%d error=%v", inserted, workspace.prepares, err)
	}
}

func TestThreadResumeRecoversFailedPreparation(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project, parent, workspace := threadFixture(t, store)
	prepareErr := errors.New("interrupted preparation")
	workspace.prepare = func(_ context.Context, thread api.Thread) (api.Thread, error) { return thread, prepareErr }
	q := threadCreateRequest(project, parent, "resume-failed")
	if _, err := store.ThreadOperation(t.Context(), q); !errors.Is(err, prepareErr) {
		t.Fatal(err)
	}
	workspace.prepare = nil
	q.Operation = "project.thread.resume"
	thread := createThreadFixture(t, store, q)
	if thread.State != api.ThreadActive || workspace.prepares != 2 {
		t.Fatalf("failed preparation not resumed: %+v %d", thread, workspace.prepares)
	}
	q.Value = encode(api.ThreadCreate{ParentConversationID: parent.ID, Title: "其他标题", Objective: "目标"})
	if _, err := store.ThreadOperation(t.Context(), q); !errors.Is(err, ErrConflict) || workspace.prepares != 2 {
		t.Fatalf("resume accepted changed command: %v %d", err, workspace.prepares)
	}
}

func TestThreadCreationLookupChecksEntireCommandWithoutMutation(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project, parent, workspace := threadFixture(t, store)
	create := threadCreateRequest(project, parent, "lookup-thread")
	create.Value = encode(api.ThreadCreate{ParentConversationID: parent.ID, Title: "标题", Objective: "目标", RuntimeID: "claude", ModelRef: &api.ThreadModelRef{GatewayID: "personal", Model: "first"}})
	lookup := create
	lookup.Operation = "project.thread.lookup"
	if _, err := store.ThreadOperation(t.Context(), lookup); !errors.Is(err, ErrNotFound) || workspace.prepares != 0 {
		t.Fatalf("lookup created missing workspace: %v %d", err, workspace.prepares)
	}
	resume := create
	resume.Operation = "project.thread.resume"
	if _, err := store.ThreadOperation(t.Context(), resume); !errors.Is(err, ErrNotFound) || workspace.prepares != 0 {
		t.Fatalf("resume created an unregistered command: %v %d", err, workspace.prepares)
	}
	created := createThreadFixture(t, store, create)
	if _, err := store.ThreadOperation(t.Context(), resume); err != nil || workspace.prepares != 1 {
		t.Fatalf("resume lost existing command: %v %d", err, workspace.prepares)
	}
	value, err := store.ThreadOperation(t.Context(), lookup)
	if err != nil || value.(api.Thread).ID != created.ID || workspace.prepares != 1 {
		t.Fatalf("lookup did not return persisted intent: %+v %v", value, err)
	}
	for _, mutate := range []func(*api.Request){
		func(q *api.Request) {
			q.Value = encode(api.ThreadCreate{ParentConversationID: parent.ID, Title: "标题", Objective: "目标", RuntimeID: "claude", ModelRef: &api.ThreadModelRef{GatewayID: "personal", Model: "second"}})
		},
		func(q *api.Request) { q.TurnID = "foreign-source" },
		func(q *api.Request) { q.ConversationID = "foreign-thread" },
	} {
		wrong := lookup
		mutate(&wrong)
		if _, err = store.ThreadOperation(t.Context(), wrong); !errors.Is(err, ErrConflict) {
			t.Fatalf("lookup ignored changed command: %+v %v", wrong, err)
		}
	}
	lookup.ConversationID = ""
	if _, err = store.ThreadOperation(t.Context(), lookup); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid lookup accepted: %v", err)
	}
	if workspace.prepares != 1 {
		t.Fatalf("lookup mutated workspace: %d", workspace.prepares)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = store.lookupThreadCreation(t.Context(), create); err == nil {
		t.Fatal("closed store returned a replay proof")
	}
}
