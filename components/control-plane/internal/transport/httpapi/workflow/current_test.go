package workflow

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestFlowHTTPSaveIsUsableAndDeleteChecksBothRevisions(t *testing.T) {
	flows := flowregistry.NewMemory()
	handler := New(Services{Flows: flows, Employees: authorizedEmployee})
	request := flowregistry.SaveDraftRequest{WorkspaceID: "workspace-a", Name: "saved-http", Scope: flowregistry.ScopePublic, Spec: flowregistry.Spec{Title: "Saved", WorkNodes: []flowspec.WorkNode{{ID: "work", Title: "Work", Kind: flowspec.WorkNodeGenerated, Employee: &flowspec.EmployeeReference{ID: "own"}, Outputs: []string{"result"}}}}}
	save := currentCommand(t, handler, "/api/v1/flow/save-draft", request, true)
	assertCode(t, save, http.StatusOK, "ok")
	current, err := flows.GetPublished(t.Context(), request.WorkspaceID, request.Name)
	if err != nil || current.Scope != flowregistry.ScopePublic || current.Tags["latest"] == "" {
		t.Fatalf("HTTP saved content is unavailable: %#v %v", current, err)
	}
	definition, err := flows.Get(t.Context(), request.WorkspaceID, request.Name)
	if err != nil {
		t.Fatal(err)
	}
	remove := flowregistry.DeleteRequest{WorkspaceID: request.WorkspaceID, Name: request.Name, ExpectedDraftRev: definition.Draft.Revision}
	assertCode(t, currentCommand(t, handler, "/api/v1/flow/delete", remove, true), http.StatusConflict, "workflow.flow.revision_conflict")
	remove.ExpectedTagRev = current.TagRevision
	assertCode(t, currentCommand(t, handler, "/api/v1/flow/delete", remove, false), http.StatusForbidden, "auth.forbidden")
	assertCode(t, currentCommand(t, handler, "/api/v1/flow/delete", remove, true), http.StatusOK, "ok")
	if _, err = flows.Get(t.Context(), request.WorkspaceID, request.Name); !errors.Is(err, flowregistry.ErrNotFound) {
		t.Fatalf("delete kept definition: %v", err)
	}
}

func TestPublicFlowHTTPDiscoveryKeepsSourceWriteAuthorization(t *testing.T) {
	flows := flowregistry.NewMemory()
	request := flowregistry.SaveDraftRequest{WorkspaceID: "origin", Name: "public-http", Scope: flowregistry.ScopePublic, SaveCurrent: true, Spec: flowregistry.Spec{Title: "Shared", WorkNodes: []flowspec.WorkNode{{ID: "work", Title: "Work", Kind: flowspec.WorkNodeGenerated, Prompt: "Work", Model: "coding", Outputs: []string{"result"}}}}}
	first, err := flows.SaveDraft(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	handler := New(Services{Flows: flows})
	get := httptest.NewRecorder()
	handler.ServeHTTP(get, authorizedRequest(t, http.MethodGet, "/api/v1/flow/get?workspaceId=workspace-a&name=public-http", nil, "workspace-a", false))
	var result struct {
		Data flowregistry.Definition `json:"data"`
	}
	if err = json.Unmarshal(get.Body.Bytes(), &result); err != nil || result.Data.WorkspaceID != "origin" || result.Data.Draft != nil {
		t.Fatalf("source or draft visibility: %#v %v", result, err)
	}
	assertCode(t, get, http.StatusOK, "ok")
	request.ExpectedRevision = first.Draft.Revision
	assertCode(t, currentCommand(t, handler, "/api/v1/flow/save-draft", request, true), http.StatusForbidden, "auth.forbidden")
	remove := flowregistry.DeleteRequest{WorkspaceID: "origin", Name: request.Name, ExpectedDraftRev: first.Draft.Revision, ExpectedTagRev: first.TagRevision}
	assertCode(t, currentCommand(t, handler, "/api/v1/flow/delete", remove, true), http.StatusForbidden, "auth.forbidden")
	request.WorkspaceID, request.ExpectedRevision = "another-origin", 0
	if _, err = flows.SaveDraft(t.Context(), request); err != nil {
		t.Fatal(err)
	}
	get = httptest.NewRecorder()
	handler.ServeHTTP(get, authorizedRequest(t, http.MethodGet, "/api/v1/flow/get?workspaceId=workspace-a&name=public-http", nil, "workspace-a", false))
	assertCode(t, get, http.StatusConflict, "workflow.flow.ambiguous")
}

func TestWorkspaceMemberCanSaveAnotherMembersFlow(t *testing.T) {
	flows := flowregistry.NewMemory()
	handler := New(Services{Flows: flows})
	input := flowregistry.SaveDraftRequest{WorkspaceID: "workspace-a", Name: "member-flow", Spec: flowregistry.Spec{Title: "Original", WorkNodes: []flowspec.WorkNode{}}}
	assertCode(t, currentCommand(t, handler, "/api/v1/flow/save-draft", input, true), http.StatusOK, "ok")
	input.ExpectedRevision, input.Spec.Title = 1, "Edited by another member"
	payload, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	request := authorizedRequest(t, http.MethodPost, "/api/v1/flow/save-draft", payload, "workspace-a", false)
	request = request.WithContext(iam.WithPrincipal(request.Context(), iam.Principal{SubjectID: "another-member", Memberships: []iam.Membership{{WorkspaceID: "workspace-a", Role: iam.WorkspaceMember}}}))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	assertCode(t, recorder, http.StatusOK, "ok")
}

func currentCommand(t *testing.T, handler *Handler, path string, body any, admin bool) *httptest.ResponseRecorder {
	t.Helper()
	payload, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, authorizedRequest(t, http.MethodPost, path, payload, "workspace-a", admin))
	return recorder
}
