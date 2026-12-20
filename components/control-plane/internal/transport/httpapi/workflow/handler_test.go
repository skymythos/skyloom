package workflow

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	flowdesign "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/authoring"
	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestFlowListUsesStrictQueryPaginationAndEnvelope(t *testing.T) {
	flows := flowregistry.NewMemory()
	for _, name := range []string{"alpha", "bravo", "charlie"} {
		if _, err := flows.SaveDraft(t.Context(), flowregistry.SaveDraftRequest{WorkspaceID: "workspace-a", Name: name, Spec: flowregistry.Spec{Title: name, WorkNodes: []flowspec.WorkNode{}}}); err != nil {
			t.Fatal(err)
		}
	}
	handler := New(Services{Flows: flows, WorkNodes: stageregistry.NewMemory()})

	request := authorizedRequest(t, http.MethodGet, "/api/v1/flow/list?workspaceId=workspace-a&page=2&size=1", nil, "workspace-a", false)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", recorder.Code, recorder.Body.String())
	}
	var envelope struct {
		Code  string                    `json:"code"`
		Data  []flowregistry.Definition `json:"data"`
		Total int                       `json:"total"`
	}
	if err := json.NewDecoder(bytes.NewReader(recorder.Body.Bytes())).Decode(&envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.Code != "ok" || envelope.Total != 3 || len(envelope.Data) != 1 || envelope.Data[0].Name != "bravo" {
		t.Fatalf("envelope = %#v", envelope)
	}

	badRequest := authorizedRequest(t, http.MethodGet, "/api/v1/flow/list?workspaceId=workspace-a&ignored=true", nil, "workspace-a", false)
	badRecorder := httptest.NewRecorder()
	handler.ServeHTTP(badRecorder, badRequest)
	assertCode(t, badRecorder, http.StatusBadRequest, "request.invalid")
}

func TestWorkflowCommandsRejectViewerAndUnknownFields(t *testing.T) {
	handler := New(Services{Flows: flowregistry.NewMemory(), WorkNodes: stageregistry.NewMemory()})
	body := []byte(`{"workspaceId":"workspace-a","name":"new-flow","expectedRevision":0,"spec":{"title":"New flow","worknodes":[]},"unexpected":true}`)
	request := authorizedRequest(t, http.MethodPost, "/api/v1/flow/save-draft", body, "workspace-a", true)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	assertCode(t, recorder, http.StatusBadRequest, "request.invalid")

	forbidden := authorizedRequest(t, http.MethodPost, "/api/v1/flow/save-draft", bytes.ReplaceAll(body, []byte(`,"unexpected":true`), nil), "workspace-a", false)
	forbiddenRecorder := httptest.NewRecorder()
	handler.ServeHTTP(forbiddenRecorder, forbidden)
	assertCode(t, forbiddenRecorder, http.StatusForbidden, "auth.forbidden")

	emptyYAML := authorizedRequest(t, http.MethodPost, "/api/v1/flow/import-draft", []byte(`{"workspaceId":"workspace-a","expectedRevision":0,"yaml":""}`), "workspace-a", true)
	emptyYAMLRecorder := httptest.NewRecorder()
	handler.ServeHTTP(emptyYAMLRecorder, emptyYAML)
	assertCode(t, emptyYAMLRecorder, http.StatusBadRequest, "request.invalid")

	emptyStageYAML := authorizedRequest(t, http.MethodPost, "/api/v1/worknode/import-draft", []byte(`{"workspaceId":"workspace-a","expectedRevision":0,"yaml":""}`), "workspace-a", true)
	emptyStageYAMLRecorder := httptest.NewRecorder()
	handler.ServeHTTP(emptyStageYAMLRecorder, emptyStageYAML)
	assertCode(t, emptyStageYAMLRecorder, http.StatusBadRequest, "request.invalid")

	forgedApproval := authorizedRequest(t, http.MethodPost, "/api/v1/flow/generated-approve", []byte(`{"workspaceId":"workspace-a","taskId":"task-1","revision":1,"expectedSha256":"digest","approvedBy":"attacker"}`), "workspace-a", true)
	forgedApprovalRecorder := httptest.NewRecorder()
	handler.ServeHTTP(forgedApprovalRecorder, forgedApproval)
	assertCode(t, forgedApprovalRecorder, http.StatusBadRequest, "request.invalid")
}

func TestFlowImportDraftAcceptsEmptyStages(t *testing.T) {
	flows := flowregistry.NewMemory()
	worknodes := stageregistry.NewMemory()
	handler := New(Services{
		Flows:        flows,
		WorkNodes:    worknodes,
		Dependencies: NewDependencyValidator(nil, worknodes, nil),
	})
	body, err := json.Marshal(map[string]any{
		"workspaceId":      "workspace-a",
		"expectedRevision": 0,
		"yaml": `apiVersion: fusion.io/v1alpha1
kind: Flow
metadata:
  name: aaa12313
  version: 0.1.0
spec:
  title: "aaa12313"
  description: ""
  worknodes: []
`,
	})
	if err != nil {
		t.Fatal(err)
	}

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, authorizedRequest(t, http.MethodPost, "/api/v1/flow/import-draft", body, "workspace-a", true))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", recorder.Code, recorder.Body.String())
	}

	definition, err := flows.Get(t.Context(), "workspace-a", "aaa12313")
	if err != nil {
		t.Fatal(err)
	}
	if definition.Draft == nil || definition.Draft.Spec.Title != "aaa12313" || len(definition.Draft.Spec.WorkNodes) != 0 {
		t.Fatalf("imported definition = %#v", definition)
	}
}

func TestKnownWorkflowPathRejectsWrongHTTPMethod(t *testing.T) {
	handler := New(Services{Flows: flowregistry.NewMemory(), WorkNodes: stageregistry.NewMemory()})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, authorizedRequest(t, http.MethodPost, "/api/v1/flow/list", []byte(`{}`), "workspace-a", true))
	assertCode(t, recorder, http.StatusMethodNotAllowed, "request.method_not_allowed")
	if got := recorder.Header().Get("Allow"); got != http.MethodGet {
		t.Fatalf("Allow = %q, want %q", got, http.MethodGet)
	}
}

func TestFlowDesignUsesIdempotencyHeaderAndStableConflictCode(t *testing.T) {
	flows := flowregistry.NewMemory()
	if _, err := flows.SaveDraft(t.Context(), flowregistry.SaveDraftRequest{WorkspaceID: "workspace-a", Name: "design-flow", Spec: flowregistry.Spec{Title: "Design", WorkNodes: []flowspec.WorkNode{}}}); err != nil {
		t.Fatal(err)
	}
	handler := New(Services{Flows: flows, WorkNodes: stageregistry.NewMemory(), Design: flowdesign.New(flows, stageregistry.NewMemory())})
	body := []byte(`{"workspaceId":"workspace-a","name":"design-flow","baseRevision":0,"operations":[{"op":"flow.setMetadata","title":"Changed"}]}`)
	missingKey := authorizedRequest(t, http.MethodPost, "/api/v1/flow/design-apply-changes", body, "workspace-a", true)
	missingRecorder := httptest.NewRecorder()
	handler.ServeHTTP(missingRecorder, missingKey)
	assertCode(t, missingRecorder, http.StatusBadRequest, "request.invalid")

	conflict := authorizedRequest(t, http.MethodPost, "/api/v1/flow/design-apply-changes", body, "workspace-a", true)
	conflict.Header.Set("Idempotency-Key", "change-1")
	conflictRecorder := httptest.NewRecorder()
	handler.ServeHTTP(conflictRecorder, conflict)
	assertCode(t, conflictRecorder, http.StatusConflict, "workflow.flow.revision_conflict")
}

func TestFlowImportRejectsObsoleteStagesField(t *testing.T) {
	flows := flowregistry.NewMemory()
	worknodes := stageregistry.NewMemory()
	handler := New(Services{
		Flows: flows, WorkNodes: worknodes,
		Dependencies: NewDependencyValidator(nil, worknodes, nil),
	})
	yaml := "apiVersion: fusion.io/v1alpha1\nkind: Flow\nmetadata: {name: legacy, version: 1.0.0}\nspec:\n  title: Legacy\n  stages:\n    - {id: run, title: Run, kind: generated, model: task-default, prompt: Run, outputs: [result]}\n"
	body, err := json.Marshal(map[string]any{"workspaceId": "workspace-a", "yaml": yaml})
	if err != nil {
		t.Fatal(err)
	}
	request := authorizedRequest(t, http.MethodPost, "/api/v1/flow/import-draft", body, "workspace-a", true)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	assertCode(t, recorder, http.StatusBadRequest, "request.invalid")
	if definitions, listErr := flows.List(t.Context(), "workspace-a"); listErr != nil || len(definitions) != 0 {
		t.Fatalf("legacy Flow import persisted definitions = %#v, %v", definitions, listErr)
	}
}

func TestWorkNodeDesignUsesWorkNodeRevisionConflictCode(t *testing.T) {
	worknodes := stageregistry.NewMemory()
	if _, err := worknodes.SaveDraft(t.Context(), stageregistry.SaveDraftRequest{WorkspaceID: "workspace-a", Name: "review", Spec: stageregistry.Spec{Title: "Review", Model: "task-default", UnitGate: "contract-check", Timeout: "PT30M", Prompt: "Review changes"}}); err != nil {
		t.Fatal(err)
	}
	handler := New(Services{Flows: flowregistry.NewMemory(), WorkNodes: worknodes, Design: flowdesign.New(flowregistry.NewMemory(), worknodes)})
	body := []byte(`{"workspaceId":"workspace-a","name":"review","baseRevision":0,"operations":[{"op":"worknode.setInstructions","title":"Changed"}]}`)
	request := authorizedRequest(t, http.MethodPost, "/api/v1/worknode/design-apply-changes", body, "workspace-a", true)
	request.Header.Set("Idempotency-Key", "worknode-change-1")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	assertCode(t, recorder, http.StatusConflict, "workflow.worknode.revision_conflict")
}

func TestFlowDesignAppliesBrowserChangeSetWithoutClientSuppliedSource(t *testing.T) {
	flows := flowregistry.NewMemory()
	seed, err := flows.SaveDraft(t.Context(), flowregistry.SaveDraftRequest{WorkspaceID: "workspace-a", Name: "aaa12313", Spec: flowregistry.Spec{Title: "aaa12313", WorkNodes: []flowspec.WorkNode{}}})
	if err != nil {
		t.Fatal(err)
	}
	handler := New(Services{Flows: flows, WorkNodes: stageregistry.NewMemory(), Design: flowdesign.New(flows, stageregistry.NewMemory()), Employees: authorizedEmployee})
	body := []byte(`{"workspaceId":"workspace-a","name":"aaa12313","baseRevision":1,"confirmHighRisk":true,"operations":[{"op":"flow.setMetadata","title":"Python 需求开发 Flow","description":"面向 Python 语言需求的需求澄清、方案设计、代码实现与质量审查流程。"},{"op":"worknode.addInline","worknode":{"id":"python-requirements","kind":"generated","employee":{"id":"own"},"model":"","title":"Python 需求分析","inputs":["user.request"],"outputs":["requirements.spec"]}},{"op":"worknode.addInline","worknode":{"id":"python-implementation","kind":"generated","employee":{"id":"own"},"model":"","title":"Python 方案与实现","inputs":["requirements.spec"],"outputs":["implementation.code","implementation.notes"],"dependsOn":["python-requirements"]}},{"op":"worknode.addInline","worknode":{"id":"python-review","kind":"generated","employee":{"id":"own"},"model":"","title":"Python 测试与代码审查","inputs":["implementation.code","implementation.notes"],"outputs":["review.report","review.tests"],"dependsOn":["python-implementation"]}}]}`)
	request := authorizedRequest(t, http.MethodPost, "/api/v1/flow/design-apply-changes", body, "workspace-a", true)
	request.Header.Set("Idempotency-Key", "browser-change-1")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	assertCode(t, recorder, http.StatusOK, "ok")

	definition, err := flows.Get(t.Context(), "workspace-a", "aaa12313")
	if err != nil {
		t.Fatal(err)
	}
	if definition.Draft == nil || definition.Draft.Revision != seed.Draft.Revision+1 || len(definition.Draft.Spec.WorkNodes) != 3 {
		t.Fatalf("applied definition = %#v", definition)
	}
}

func authorizedRequest(t *testing.T, method, target string, body []byte, workspaceID string, admin bool) *http.Request {
	t.Helper()
	request := httptest.NewRequest(method, target, bytes.NewReader(body))
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	role := iam.WorkspaceViewer
	if admin {
		role = iam.WorkspaceAdmin
	}
	principal := iam.Principal{SubjectID: "user-a", Memberships: []iam.Membership{{WorkspaceID: workspaceID, Role: role}}}
	return request.WithContext(iam.WithPrincipal(context.Background(), principal))
}

func assertCode(t *testing.T, recorder *httptest.ResponseRecorder, status int, want string) {
	t.Helper()
	if recorder.Code != status {
		t.Fatalf("status = %d, want %d: %s", recorder.Code, status, recorder.Body.String())
	}
	var envelope struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(bytes.NewReader(recorder.Body.Bytes())).Decode(&envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.Code != want {
		t.Fatalf("code = %q, want %q", envelope.Code, want)
	}
}

func TestDraftImportsAcceptOmittedMetadataVersion(t *testing.T) {
	flows := flowregistry.NewMemory()
	worknodes := stageregistry.NewMemory()
	handler := New(Services{
		Flows:        flows,
		WorkNodes:    worknodes,
		Dependencies: NewDependencyValidator(nil, worknodes, nil),
	})

	workNodeYAML := "apiVersion: fusion.io/v1alpha1\nkind: WorkNode\nmetadata:\n  name: draft-worknode\nspec:\n  title: Draft WorkNode\n  model: task-default\n  unitGate: manual\n  timeout: PT30M\n  prompt: Check the repository\n"
	wnBody, err := json.Marshal(map[string]any{"workspaceId": "workspace-a", "yaml": workNodeYAML})
	if err != nil {
		t.Fatal(err)
	}
	wnRec := httptest.NewRecorder()
	handler.ServeHTTP(wnRec, authorizedRequest(t, http.MethodPost, "/api/v1/worknode/import-draft", wnBody, "workspace-a", true))
	assertCode(t, wnRec, http.StatusOK, "ok")

	flowYAML := "apiVersion: fusion.io/v1alpha1\nkind: Flow\nmetadata:\n  name: draft-flow\nspec:\n  title: Draft Flow\n  worknodes:\n    - id: run\n      title: Run\n      kind: generated\n      model: task-default\n      prompt: Check the repository\n      outputs: [result]\n"
	flowBody, err := json.Marshal(map[string]any{"workspaceId": "workspace-a", "yaml": flowYAML})
	if err != nil {
		t.Fatal(err)
	}
	flowRec := httptest.NewRecorder()
	handler.ServeHTTP(flowRec, authorizedRequest(t, http.MethodPost, "/api/v1/flow/import-draft", flowBody, "workspace-a", true))
	assertCode(t, flowRec, http.StatusOK, "ok")
}
