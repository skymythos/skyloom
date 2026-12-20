package agentconversation

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store/memstore"
)

func projectExecutionScope(t *testing.T, store *Store, parent api.Conversation, turn api.Turn) *localSessionTools {
	t.Helper()
	var allowed atomic.Bool
	allowed.Store(true)
	client, err := openSessionAuthorization(t.Context(), sessionToolAuthorization(t, &allowed))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return &localSessionTools{store: store, authorization: client, request: native.RunRequest{WorkspaceID: parent.WorkspaceID, ConversationID: parent.ID, TurnID: turn.ID}}
}

func TestLocalProjectReviewRetryAndStaleCAS(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project, parent, _ := threadFixture(t, store)
	turn := parentThreadSource(t, store, parent)
	scope := projectExecutionScope(t, store, parent, turn)
	store.SetThreadWorkspace(&capturingThreadWorkspace{})
	thread := createThreadFixture(t, store, threadCreateRequest(project, parent, "retry-thread", "repo"))
	thread = bindThreadFixture(t, store, thread, 1)
	thread = completeThreadFixture(t, store, thread, "retry-delivery")
	raw, _, err := scope.executeProjectTool(t.Context(), native.SessionToolProjectThreadDeliveryCapture, encode(map[string]string{"threadId": thread.ID, "deliveryId": thread.Overview.LatestDelivery.ID}), "capture")
	var delivery api.DeliveryRevision
	if err != nil || json.Unmarshal(raw, &delivery) != nil {
		t.Fatalf("capture=%s err=%v", raw, err)
	}
	args := localProjectArgs{ThreadID: thread.ID, Status: api.ThreadReviewAccepted, Note: "已核验", ExpectedRevision: thread.Revision, DeliveryID: delivery.ID, DeliveryDigest: delivery.Digest, RequirementsRevision: thread.RequirementsRevision, ExecutionGeneration: thread.ExecutionGeneration}
	first, _, err := scope.executeProjectTool(t.Context(), native.SessionToolProjectThreadReview, encode(args), "same-call")
	if err != nil {
		t.Fatal(err)
	}
	retry, _, err := scope.executeProjectTool(t.Context(), native.SessionToolProjectThreadReview, encode(args), "same-call")
	var accepted, replay api.Thread
	if err != nil || json.Unmarshal(first, &accepted) != nil || json.Unmarshal(retry, &replay) != nil || accepted.Revision != replay.Revision || replay.ReviewStatus != api.ThreadReviewAccepted {
		t.Fatalf("review retry changed durable state: first=%s retry=%s err=%v", first, retry, err)
	}
	if _, recoverable, err := scope.executeProjectTool(t.Context(), native.SessionToolProjectThreadReview, encode(args), "different-call"); !errors.Is(err, ErrConflict) || !recoverable {
		t.Fatalf("stale CAS must require re-read: recoverable=%v err=%v", recoverable, err)
	}
	args.Note = "同调用编号修改内容"
	if _, _, err = scope.executeProjectTool(t.Context(), native.SessionToolProjectThreadReview, encode(args), "same-call"); !errors.Is(err, ErrConflict) {
		t.Fatalf("idempotent call accepted new content: %v", err)
	}
	current, err := store.Thread(t.Context(), thread.WorkspaceID, thread.ID)
	if err != nil || current.Revision != accepted.Revision || current.ReviewNote != "已核验" {
		t.Fatalf("failed review changed evidence: %+v err=%v", current, err)
	}
}

func TestLocalProjectRejectsWrongWorkspaceAndParent(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project, parent, _ := threadFixture(t, store)
	turn := parentThreadSource(t, store, parent)
	scope := projectExecutionScope(t, store, parent, turn)
	thread := createThreadFixture(t, store, threadCreateRequest(project, parent, "owned-thread"))
	otherParent := parent
	otherParent.ID = "foreign-parent"
	if _, err := scope.ownedProjectThread(t.Context(), localProjectScope{project: project, conversation: otherParent}, thread.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("same-project other parent allowed: %v", err)
	}
	scope.request.WorkspaceID = "foreign-workspace"
	if _, _, err := scope.executeProjectTool(t.Context(), native.SessionToolProjectThreadGet, encode(map[string]string{"threadId": thread.ID}), "wrong-workspace"); err == nil {
		t.Fatal("other workspace reached project detail")
	}
	scope.request.WorkspaceID = parent.WorkspaceID
	child := parent
	child.ID, child.ThreadID = thread.ID, thread.ID
	if projectMainSession(localProjectScope{project: project, conversation: child}) {
		t.Fatal("child Thread acquired project main capabilities")
	}
}

func openProjectRecoveryStore(t *testing.T, root string, engine *memstore.MemStore) *Store {
	t.Helper()
	store, err := Open(root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	backend, err := projectmemory.NewStoreBackend(engine, func(_ context.Context, _ string, op func() error) error { return op() })
	if err != nil {
		t.Fatal(err)
	}
	store.SetProjectMemoryBackend(backend)
	return store
}

func nextProjectSource(t *testing.T, store *Store, parent api.Conversation) api.Turn {
	t.Helper()
	input := fixture("recovered-source")
	input.Conversation, input.CreateConversation = parent, false
	input.Message.ConversationID, input.Turn.ConversationID = parent.ID, parent.ID
	accepted, _, err := store.Accept(t.Context(), input, "recovered-source")
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Start(t.Context(), parent.WorkspaceID, parent.ID, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	return accepted.Turn
}

func TestLocalProjectMemoryCannotReviveDisabledRecordAfterRestart(t *testing.T) {
	t.Parallel()
	root, engine := canonicalTemp(t), memstore.New()
	store := openProjectRecoveryStore(t, root, engine)
	project, parent, _ := threadFixture(t, store)
	turn := parentThreadSource(t, store, parent)
	scope := projectExecutionScope(t, store, parent, turn)
	args := encode(map[string]string{"title": "长期约定", "content": "经核验的结论"})
	raw, _, err := scope.executeProjectTool(t.Context(), native.SessionToolProjectMemoryRemember, args, "remember")
	var memory api.ProjectMemory
	if err != nil || json.Unmarshal(raw, &memory) != nil || memory.SourceTurnID != turn.ID || memory.SourceConversationID != parent.ID {
		t.Fatalf("source lost: %s err=%v", raw, err)
	}
	if err = store.AppendNative(t.Context(), parent.WorkspaceID, parent.ID, turn.ID, native.Event{Sequence: 1, Kind: "completed"}); err != nil {
		t.Fatal(err)
	}
	memory.Disabled = true
	if _, err = store.ProjectOperation(t.Context(), api.Request{Operation: "project.memory.upsert", WorkspaceID: parent.WorkspaceID, ProjectID: project.ID, IdempotencyKey: "disable-memory", ExpectedRevision: memory.Revision, Value: encode(memory)}); err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openProjectRecoveryStore(t, root, engine)
	turn = nextProjectSource(t, reopened, parent)
	scope = projectExecutionScope(t, reopened, parent, turn)
	if _, _, err = scope.executeProjectTool(t.Context(), native.SessionToolProjectMemoryRemember, args, "remember-next-turn"); !errors.Is(err, ErrConflict) {
		t.Fatalf("disabled record revived after restart: %v", err)
	}
	result, err := reopened.ProjectOperation(t.Context(), api.Request{Operation: "project.memory.list", WorkspaceID: parent.WorkspaceID, ProjectID: project.ID, Status: "all"})
	if err != nil {
		t.Fatal(err)
	}
	items := result.([]api.ProjectMemory)
	if len(items) != 1 || items[0].ID != memory.ID || !items[0].Disabled || items[0].SourceTurnID == turn.ID {
		t.Fatalf("disabled provenance changed: %+v", items)
	}
}
