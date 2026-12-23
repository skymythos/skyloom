package agentconversation

import (
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestLocalProjectMCPStoreAndScope(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project, parent, _ := threadFixture(t, store)
	source := parentThreadSource(t, store, parent)
	store.SetThreadWorkspace(&capturingThreadWorkspace{})
	thread := createThreadFixture(t, store, threadCreateRequest(project, parent, "local-thread", "repo"))
	thread = bindThreadFixture(t, store, thread, 1)
	thread = completeThreadFixture(t, store, thread, "local")
	var allowed atomic.Bool
	allowed.Store(true)
	names := []string{native.SessionToolProjectMemoryRecall, native.SessionToolProjectMemoryRemember, native.SessionToolProjectThreadGet, native.SessionToolProjectThreadDeliveryGet, native.SessionToolProjectThreadDeliveryCapture, native.SessionToolProjectThreadReview}
	run := native.RunRequest{WorkspaceID: parent.WorkspaceID, ConversationID: parent.ID, TurnID: source.ID, RuntimeGeneration: 7, SessionTools: &native.SessionTools{Version: native.SessionToolsProjectVersion, Tools: names, Authorization: sessionToolAuthorization(t, &allowed)}}
	server := &Server{store: store, generation: 7}
	request, closeTools, err := server.openLocalSessionTools(t.Context(), run)
	if err != nil {
		t.Fatal(err)
	}
	defer closeTools()
	if len(request.MCPServers) != 1 || request.MCPServers[0].Name != "skymythos-project" {
		t.Fatalf("endpoints: %+v", request.MCPServers)
	}
	endpoint := request.MCPServers[0]
	raw, _ := json.Marshal(endpoint.ReadOnlyTools)
	if string(raw) != `["project_memory_recall__v1","project_thread_get__v1","project_thread_delivery_get__v1"]` {
		t.Fatalf("readonly %s", raw)
	}
	client := sessionToolClient(t, endpoint)
	listing, err := client.ListTools(t.Context(), nil)
	if err != nil || len(listing.Tools) != 6 {
		t.Fatalf("directory: %+v %v", listing, err)
	}
	callLocalSessionTool(t, client, native.SessionToolProjectMemoryRemember, map[string]any{"title": "约定", "content": "长期有效"}, false)
	recall := callLocalSessionTool(t, client, native.SessionToolProjectMemoryRecall, map[string]any{"query": "约定"}, false)
	result, _ := json.Marshal(recall.StructuredContent)
	if !strings.Contains(string(result), "长期有效") {
		t.Fatalf("memory: %s", result)
	}
	callLocalSessionTool(t, client, native.SessionToolProjectMemoryRecall, map[string]any{"query": "x", "projectId": "other"}, true)
	callLocalSessionTool(t, client, native.SessionToolProjectThreadGet, map[string]any{"threadId": thread.ID}, false)
	foreignProject := createProjectFixture(t, store, "foreign-project")
	foreignParent := fixture("foreign-parent").Conversation
	foreignParent.ProjectID, foreignParent.EnvironmentGeneration = foreignProject.ID, 7
	foreignParent, err = store.Prepare(t.Context(), foreignParent)
	if err != nil {
		t.Fatal(err)
	}
	foreign := createThreadFixture(t, store, threadCreateRequest(foreignProject, foreignParent, "foreign-thread"))
	callLocalSessionTool(t, client, native.SessionToolProjectThreadGet, map[string]any{"threadId": foreign.ID}, true)
	if _, err = store.ActionMode(t.Context(), parent.WorkspaceID, parent.ID, "confirm_each", parent.ActionModeRevision); err != nil {
		t.Fatal(err)
	}
	callLocalSessionTool(t, client, native.SessionToolProjectThreadDeliveryCapture, map[string]any{"threadId": thread.ID, "deliveryId": thread.Overview.LatestDelivery.ID}, true)
	binding, err := store.Binding(t.Context(), parent.WorkspaceID, parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.ActionMode(t.Context(), parent.WorkspaceID, parent.ID, "automatic", binding.ActionModeRevision); err != nil {
		t.Fatal(err)
	}
	capture := callLocalSessionTool(t, client, native.SessionToolProjectThreadDeliveryCapture, map[string]any{"threadId": thread.ID, "deliveryId": thread.Overview.LatestDelivery.ID}, false)
	var snapshot api.DeliveryRevision
	data, _ := json.Marshal(capture.StructuredContent)
	if err = json.Unmarshal(data, &snapshot); err != nil || snapshot.Digest == "" {
		t.Fatalf("capture: %s %v", data, err)
	}
	callLocalSessionTool(t, client, native.SessionToolProjectThreadDeliveryGet, map[string]any{"threadId": thread.ID, "deliveryId": snapshot.ID}, false)
	review := map[string]any{"threadId": thread.ID, "status": "accepted", "note": "核验", "expectedRevision": thread.Revision, "deliveryId": snapshot.ID, "deliveryDigest": "stale", "requirementsRevision": thread.RequirementsRevision, "executionGeneration": thread.ExecutionGeneration}
	callLocalSessionTool(t, client, native.SessionToolProjectThreadReview, review, true)
	review["deliveryDigest"] = snapshot.Digest
	callLocalSessionTool(t, client, native.SessionToolProjectThreadReview, review, false)
	allowed.Store(false)
	callLocalSessionTool(t, client, native.SessionToolProjectMemoryRecall, map[string]any{}, true)
	allowed.Store(true)
	callLocalSessionTool(t, client, native.SessionToolProjectThreadGet, map[string]any{"threadId": "missing"}, true)
	if err = store.AppendNative(t.Context(), parent.WorkspaceID, parent.ID, source.ID, native.Event{Sequence: 1, Kind: "completed"}); err != nil {
		t.Fatal(err)
	}
	callLocalSessionTool(t, client, native.SessionToolProjectMemoryRecall, map[string]any{}, true)
}

func TestLocalProjectSharedAndMutationBarriers(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project, parent, _ := threadFixture(t, store)
	turn := parentThreadSource(t, store, parent)
	scope := &localSessionTools{store: store, request: native.RunRequest{WorkspaceID: parent.WorkspaceID, ConversationID: parent.ID, TurnID: turn.ID}}
	for _, shared := range []api.Turn{{PersonalMemorySnapshotID: "shared-context-v1:no-private-memory"}, {Instructions: &api.InstructionSnapshot{Sources: []api.InstructionSource{{Kind: "group_context"}}}}} {
		if _, err := scope.projectScope(t.Context(), shared, native.SessionToolProjectMemoryRecall); err == nil {
			t.Fatal("shared memory allowed")
		}
	}
	if _, err := scope.projectScope(t.Context(), turn, native.SessionToolProjectThreadDeliveryCapture); err != nil {
		t.Fatalf("allowed mutation: %v", err)
	}
	if _, err := store.db.ExecContext(t.Context(), `UPDATE events SET document=json_remove(document,'$.data.actionMode') WHERE conversation=? AND json_extract(document,'$.type')='turn.accepted'`, parent.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := scope.projectScope(t.Context(), turn, native.SessionToolProjectThreadDeliveryCapture); err != nil {
		t.Fatalf("legacy accepted mode: %v", err)
	}
	changed, err := store.ActionMode(t.Context(), parent.WorkspaceID, parent.ID, "confirm_each", parent.ActionModeRevision)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = scope.projectScope(t.Context(), turn, native.SessionToolProjectThreadDeliveryCapture); err == nil {
		t.Fatal("legacy current confirm_each allowed")
	}
	if _, err = store.ActionMode(t.Context(), parent.WorkspaceID, parent.ID, "automatic", changed.ActionModeRevision); err != nil {
		t.Fatal(err)
	}
	plan := turn
	plan.WorkMode = "plan"
	if _, err := scope.projectScope(t.Context(), plan, native.SessionToolProjectThreadDeliveryCapture); err == nil {
		t.Fatal("plan mutation allowed")
	}
	project.Archived = true
	if _, err := store.db.ExecContext(t.Context(), `UPDATE projects SET document=? WHERE id=?`, encode(project), project.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := scope.projectScope(t.Context(), turn, native.SessionToolProjectThreadDeliveryCapture); err == nil {
		t.Fatal("archived mutation allowed")
	}
}

func TestLocalProjectOutputValidation(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{`null`, `[]`, `{"other":[]}`, strings.Repeat("x", 257<<10)} {
		if validateProjectOutput(native.SessionToolProjectMemoryRecall, json.RawMessage(raw)) == nil {
			t.Fatalf("invalid output accepted: %.40s", raw)
		}
	}
	if err := validateProjectOutput(native.SessionToolProjectMemoryRecall, json.RawMessage(`{"items":[]}`)); err != nil {
		t.Fatal(err)
	}
}
