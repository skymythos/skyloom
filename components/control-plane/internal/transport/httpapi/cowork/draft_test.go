package agentshttp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresDraftOnlyCreatesAndRetainsIncompleteConfiguration(t *testing.T) {
	handler, store := draftOnlyPostgresHandler(t)
	definition := initialEditorDefinition()
	if response := saveEditorDefinition(t, handler, workspaceMember(), definition, 0, false); response.Code != 400 {
		t.Fatalf("strict initial save: %d %s", response.Code, response.Body.String())
	}
	if response := saveEditorDefinition(t, handler, workspaceMember(), definition, 0, true); response.Code != 200 {
		t.Fatalf("initial editor save: %d %s", response.Code, response.Body.String())
	}
	definition["name"], definition["repositories"] = "", []any{map[string]any{"url": "https://"}}
	definition["trigger"], definition["state"] = map[string]any{"kind": "event"}, map[string]any{"from": "half"}
	definition["runAs"], definition["updatedBy"] = "another-user", "another-user"
	node := definition["workGraph"].(map[string]any)["workNodes"].([]any)[0].(map[string]any)
	node["agentRef"] = map[string]any{"employeeId": "employee", "employeeRevision": 1}
	if response := saveEditorDefinition(t, handler, workspaceMember(), definition, 1, true); response.Code != 200 {
		t.Fatalf("intermediate editor save: %d %s", response.Code, response.Body.String())
	}
	current, err := store.GetDefinition(t.Context(), "w", "editor-created")
	if err != nil || current.Revision != 2 || current.Name != "" || len(current.Repositories) != 1 || current.Repositories[0].URL != "https://" || current.Trigger.Kind != "event" || current.Graph.WorkNodes[0].AgentRef.EmployeeID != "employee" || current.Graph.WorkNodes[0].AgentRef.EmployeeRevision != 1 {
		t.Fatalf("unfinished configuration was lost: %#v %v", current, err)
	}
	if current.RunAs != workspaceMember().SubjectID || current.UpdatedBy != workspaceMember().SubjectID {
		t.Fatal("editor payload replaced trusted actor")
	}
	if _, err = store.LatestRevision(t.Context(), "w", current.ID); !errors.Is(err, agentsservice.ErrNotFound) {
		t.Fatalf("draft generated an executable revision: %v", err)
	}
	if response := saveEditorDefinition(t, handler, workspaceMember(), definition, 2, false); response.Code != 400 {
		t.Fatalf("strict final save accepted unfinished content: %d %s", response.Code, response.Body.String())
	}
	response := serveRead(handler, "GET", "/api/v1/cowork/definition-get?workspaceId=w&definitionId=editor-created", "", workspaceMember())
	if response.Code != 200 || !strings.Contains(response.Body.String(), `"employeeId":"employee"`) || !strings.Contains(response.Body.String(), `"revision":2`) {
		t.Fatalf("failed final save lost editor content: %d %s", response.Code, response.Body.String())
	}
}

func TestPostgresDraftOnlyKeepsCASAndWorkspaceWriterAuthorization(t *testing.T) {
	handler, store := draftOnlyPostgresHandler(t)
	definition := initialEditorDefinition()
	if response := saveEditorDefinition(t, handler, workspaceMember(), definition, 0, true); response.Code != 200 {
		t.Fatalf("seed: %d %s", response.Code, response.Body.String())
	}
	viewer := iam.Principal{SubjectID: "viewer", Memberships: []iam.Membership{{WorkspaceID: "w", Role: iam.WorkspaceViewer}}}
	for _, test := range []struct {
		principal iam.Principal
		revision  uint64
		status    int
	}{{workspaceMember(), 0, 409}, {viewer, 1, 403}, {iam.Principal{SubjectID: "other", Memberships: []iam.Membership{{WorkspaceID: "other", Role: iam.WorkspaceAdmin}}}, 1, 403}} {
		response := saveEditorDefinition(t, handler, test.principal, definition, test.revision, true)
		if response.Code != test.status {
			t.Fatalf("writer/CAS: %d %s", response.Code, response.Body.String())
		}
	}
	definition["workspaceId"] = "other"
	if response := saveEditorDefinition(t, handler, workspaceMember(), definition, 1, true); response.Code != 400 {
		t.Fatalf("workspace mismatch accepted: %d %s", response.Code, response.Body.String())
	}
	current, err := store.GetDefinition(t.Context(), "w", "editor-created")
	if err != nil || current.Revision != 1 {
		t.Fatalf("rejected request mutated definition: %#v %v", current, err)
	}
}

func TestDraftOnlyRejectsNodeExecutionInjectionAndDuplicateIdentity(t *testing.T) {
	handler := Handler{Service: &agentsservice.Service{Store: &readStore{}}}
	for _, field := range []string{"prompt", "rolePrompt", "agentRuntime", "agentCapabilities"} {
		definition := initialEditorDefinition()
		node := definition["workGraph"].(map[string]any)["workNodes"].([]any)[0].(map[string]any)
		node[field] = "injected"
		if response := saveEditorDefinition(t, handler, workspaceMember(), definition, 0, true); response.Code != 400 {
			t.Fatalf("injected %s accepted: %d %s", field, response.Code, response.Body.String())
		}
	}
	for _, field := range []string{"model", "capabilities"} {
		definition := initialEditorDefinition()
		node := definition["workGraph"].(map[string]any)["workNodes"].([]any)[0].(map[string]any)
		node["agentRef"] = map[string]any{"employeeId": "employee", "employeeRevision": 1}
		if field == "capabilities" {
			node[field] = []string{"skill/s@v1"}
		} else {
			node[field] = "gpt-5"
		}
		if response := saveEditorDefinition(t, handler, workspaceMember(), definition, 0, true); response.Code != 400 {
			t.Fatalf("mixed agentRef + %s accepted: %d %s", field, response.Code, response.Body.String())
		}
	}
	definition := initialEditorDefinition()
	graph := definition["workGraph"].(map[string]any)
	graph["workNodes"] = append(graph["workNodes"].([]any), graph["workNodes"].([]any)[0])
	if response := saveEditorDefinition(t, handler, workspaceMember(), definition, 0, true); response.Code != 400 {
		t.Fatalf("duplicate node identity accepted: %d %s", response.Code, response.Body.String())
	}
}

func TestPostgresDraftOnlyFinalSaveCreatesSnapshotWithoutPublish(t *testing.T) {
	handler, store := draftOnlyPostgresHandler(t)
	handler.Service.Resolve = func(context.Context, iam.Principal, automation.Definition) ([]automation.Capability, error) {
		return nil, nil
	}
	definition := initialEditorDefinition()
	if response := saveEditorDefinition(t, handler, workspaceMember(), definition, 0, true); response.Code != 200 {
		t.Fatalf("initial draft: %d %s", response.Code, response.Body.String())
	}
	node := definition["workGraph"].(map[string]any)["workNodes"].([]any)[0].(map[string]any)
	node["task"] = "Execute the task"
	node["agentRef"] = map[string]any{"employeeId": "employee", "employeeRevision": 1}
	if response := saveEditorDefinition(t, handler, workspaceMember(), definition, 1, false); response.Code != 200 {
		t.Fatalf("final save: %d %s", response.Code, response.Body.String())
	}
	frozen, err := store.LatestRevision(t.Context(), "w", "editor-created")
	if err != nil || frozen.Definition.Revision != 2 || automation.Verify(frozen) != nil {
		t.Fatalf("final save did not create an immutable snapshot: %#v %v", frozen, err)
	}
	node["task"] = ""
	if response := saveEditorDefinition(t, handler, workspaceMember(), definition, 2, true); response.Code != 200 {
		t.Fatalf("next draft: %d %s", response.Code, response.Body.String())
	}
	current, err := store.LatestRevision(t.Context(), "w", "editor-created")
	if err != nil || current.Digest != frozen.Digest || current.Definition.Revision != 2 {
		t.Fatalf("next draft replaced executable snapshot: %#v %v", current, err)
	}
}

func TestPostgresDraftOnlyNewDefinitionCannotCreateRun(t *testing.T) {
	handler, store := draftOnlyPostgresHandler(t)
	response := saveEditorDefinition(t, handler, workspaceMember(), initialEditorDefinition(), 0, true)
	if response.Code != 200 || !strings.Contains(response.Body.String(), `"publishedRevision":null`) {
		t.Fatalf("unfinished new identity acquired runtime version: %d %s", response.Code, response.Body.String())
	}
	request := httptest.NewRequest("POST", "/api/v1/cowork/run-create", strings.NewReader(`{"workspaceId":"w","definitionId":"editor-created","inputs":{}}`))
	request.Header.Set("Idempotency-Key", "draft-only-run-request")
	request = request.WithContext(iam.WithPrincipal(request.Context(), workspaceMember()))
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != 404 || !strings.Contains(response.Body.String(), "cowork.not_found") {
		t.Fatalf("unfinished new definition could run: %d %s", response.Code, response.Body.String())
	}
	var count int
	if err := store.Pool.QueryRow(t.Context(), `SELECT count(*) FROM cowork_dag_runs WHERE workspace_id='w'`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("unfinished new definition created a run: count=%d error=%v", count, err)
	}
}

func initialEditorDefinition() map[string]any {
	return map[string]any{"id": "editor-created", "workspaceId": "w", "name": "New automation", "executionClass": "job", "activation": "manual", "trigger": map[string]any{"kind": "manual"}, "workGraph": map[string]any{"workNodes": []any{map[string]any{"id": "s1", "name": "Step 1", "task": "", "inputs": []any{}, "outputs": []any{}, "timeout": "60m", "retries": "0"}}, "edges": []any{}}}
}

func saveEditorDefinition(t *testing.T, handler Handler, principal iam.Principal, definition map[string]any, expected uint64, draftOnly bool) *httptest.ResponseRecorder {
	t.Helper()
	request := map[string]any{"workspaceId": "w", "definition": definition, "expectedRevision": expected}
	if draftOnly {
		request["draftOnly"] = true
	}
	body, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	return serveRead(handler, "POST", "/api/v1/cowork/definition-save", string(body), principal)
}

type editingEmployee struct{}

func (editingEmployee) Resolve(context.Context, iam.Principal, string, automation.AgentReference, string) (agentsservice.HubAgent, error) {
	return agentsservice.HubAgent{Instructions: "Execute assigned work", Model: "coding", RuntimeID: "codex"}, nil
}

func draftOnlyPostgresHandler(t *testing.T) (Handler, agentsservice.PostgresStore) {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	store := agentsservice.PostgresStore{Pool: pool}
	if err = store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	return Handler{Service: &agentsservice.Service{Store: store, Lifecycle: store, Agents: editingEmployee{}}}, store
}
