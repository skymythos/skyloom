package workflow

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func auditCommand(t *testing.T, handler *Handler, kind, action string, body any, principal iam.Principal) *httptest.ResponseRecorder {
	t.Helper()
	payload, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	request := authorizedRequest(t, http.MethodPost, "/api/v1/"+kind+"/"+action, payload, "workspace-a", false)
	request = request.WithContext(iam.WithPrincipal(request.Context(), principal))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func workflowAuditMember(subject string, role iam.WorkspaceRole) iam.Principal {
	return iam.Principal{SubjectID: subject, Memberships: []iam.Membership{{WorkspaceID: "workspace-a", Role: role}}}
}

func workflowAuditDefinition(t *testing.T, response *httptest.ResponseRecorder, imported bool) map[string]any {
	t.Helper()
	var envelope struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if imported {
		definition, ok := envelope.Data["definition"].(map[string]any)
		if !ok {
			t.Fatalf("missing imported definition: %s", response.Body.String())
		}
		return definition
	}
	return envelope.Data
}

func TestHTTPResourceAuditAndDeleteTiers(t *testing.T) {
	for _, kind := range []string{"flow", "worknode"} {
		t.Run(kind, func(t *testing.T) {
			worknodes := stageregistry.NewMemory()
			handler := New(Services{Flows: flowregistry.NewMemory(), WorkNodes: worknodes, Dependencies: NewDependencyValidator(nil, worknodes, nil), Employees: authorizedEmployee})
			spec := map[string]any{"title": "Audit", "worknodes": []any{map[string]any{"id": "work", "title": "Work", "kind": "generated", "employee": map[string]any{"id": "own"}, "model": "", "outputs": []string{"result"}}}}
			if kind == "worknode" {
				spec = map[string]any{"title": "Review", "employee": map[string]any{"id": "own"}, "model": "", "unitGate": "contract-check", "prompt": ""}
			}
			owner := workflowAuditMember("creator", iam.WorkspaceMember)
			editor := workflowAuditMember("editor", iam.WorkspaceMember)
			request := map[string]any{"workspaceId": "workspace-a", "name": "audited", "expectedRevision": 0, "spec": spec}
			created := auditCommand(t, handler, kind, "save-draft", request, owner)
			assertCode(t, created, http.StatusOK, "ok")
			first := workflowAuditDefinition(t, created, false)
			if first["createdBy"] != "creator" || first["updatedBy"] != "creator" || first["createdAt"] == "" || first["updatedAt"] == "" {
				t.Fatalf("creation audit: %#v", first)
			}
			request["expectedRevision"] = 1
			edited := auditCommand(t, handler, kind, "save-draft", request, editor)
			assertCode(t, edited, http.StatusOK, "ok")
			current := workflowAuditDefinition(t, edited, false)
			if current["createdBy"] != "creator" || current["createdAt"] != first["createdAt"] || current["updatedBy"] != "editor" || current["updatedAt"] == first["updatedAt"] {
				t.Fatalf("edit audit: %#v", current)
			}
			remove := map[string]any{"workspaceId": "workspace-a", "name": "audited", "expectedDraftRevision": 2, "expectedTagRevision": current["tagRevision"]}
			assertCode(t, auditCommand(t, handler, kind, "delete", remove, editor), http.StatusForbidden, "auth.forbidden")
			remove["expectedDraftRevision"] = 1
			assertCode(t, auditCommand(t, handler, kind, "delete", remove, owner), http.StatusConflict, "workflow."+kind+".revision_conflict")
			remove["expectedDraftRevision"] = 2
			assertCode(t, auditCommand(t, handler, kind, "delete", remove, owner), http.StatusOK, "ok")
			checkHTTPAuditSpoofing(t, handler, kind, request, owner)
			// 无工作区成员关系的平台 Admin 必须能保存和删除。
			platform := iam.Principal{SubjectID: "platform", PlatformRole: iam.PlatformRoleAdmin}
			request["expectedRevision"], request["name"] = 0, "audited"
			assertCode(t, auditCommand(t, handler, kind, "save-draft", request, platform), http.StatusOK, "ok")
			remove["expectedDraftRevision"], remove["expectedTagRevision"] = 1, 1
			assertCode(t, auditCommand(t, handler, kind, "delete", remove, platform), http.StatusOK, "ok")
		})
	}
}

func checkHTTPAuditSpoofing(t *testing.T, handler *Handler, kind string, request map[string]any, owner iam.Principal) {
	t.Helper()
	request["name"], request["expectedRevision"] = "forged", 0
	for _, field := range []string{"createdBy", "updatedBy", "createdAt", "updatedAt"} {
		request[field] = "forged"
		assertCode(t, auditCommand(t, handler, kind, "save-draft", request, owner), http.StatusBadRequest, "request.invalid")
		delete(request, field)
	}
}

func TestHTTPImportBindsAuditToAuthenticatedPrincipal(t *testing.T) {
	for _, kind := range []string{"flow", "worknode"} {
		t.Run(kind, func(t *testing.T) {
			worknodes := stageregistry.NewMemory()
			handler := New(Services{Flows: flowregistry.NewMemory(), WorkNodes: worknodes, Dependencies: NewDependencyValidator(nil, worknodes, nil), Employees: authorizedEmployee})
			yaml := "apiVersion: fusion.io/v1alpha1\nkind: Flow\nmetadata:\n  name: imported\n  version: 1.0.0\nspec:\n  title: Imported\n  worknodes: []\n"
			if kind == "worknode" {
				yaml = "apiVersion: fusion.io/v1alpha1\nkind: WorkNode\nmetadata:\n  name: imported\n  version: 1.0.0\nspec:\n  title: Imported\n  employee: {id: own}\n  model: \"\"\n  prompt: \"\"\n  unitGate: contract-check\n"
			}
			request := map[string]any{"workspaceId": "workspace-a", "expectedRevision": 0, "yaml": yaml}
			owner := workflowAuditMember("importer", iam.WorkspaceMember)
			imported := auditCommand(t, handler, kind, "import-draft", request, owner)
			assertCode(t, imported, http.StatusOK, "ok")
			first := workflowAuditDefinition(t, imported, true)
			if first["createdBy"] != "importer" || first["updatedBy"] != "importer" {
				t.Fatalf("import audit: %#v", first)
			}
			request["expectedRevision"] = 1
			updated := auditCommand(t, handler, kind, "import-draft", request, workflowAuditMember("other", iam.WorkspaceMember))
			assertCode(t, updated, http.StatusOK, "ok")
			current := workflowAuditDefinition(t, updated, true)
			if current["createdBy"] != "importer" || current["createdAt"] != first["createdAt"] || current["updatedBy"] != "other" {
				t.Fatalf("reimport audit: %#v", current)
			}
		})
	}
}

func TestHTTPPlatformAdminCanReadUnassignedExecutionLibrary(t *testing.T) {
	flows := flowregistry.NewMemory()
	if _, err := flows.SaveDraft(t.Context(), flowregistry.SaveDraftRequest{WorkspaceID: "workspace-a", Name: "source", Spec: flowregistry.Spec{Title: "Source"}}); err != nil {
		t.Fatal(err)
	}
	handler := New(Services{Flows: flows, WorkNodes: stageregistry.NewMemory()})
	for _, path := range []string{"flow/list?workspaceId=workspace-a", "flow/get?workspaceId=workspace-a&name=source", "worknode/list?workspaceId=workspace-a"} {
		for _, tc := range []struct {
			principal iam.Principal
			status    int
			code      string
		}{
			{iam.Principal{SubjectID: "platform", PlatformRole: iam.PlatformRoleAdmin}, http.StatusOK, "ok"},
			{iam.Principal{SubjectID: "ops", PlatformRole: iam.PlatformRoleOperations}, http.StatusForbidden, "auth.forbidden"},
			{workflowAuditMember("viewer", iam.WorkspaceViewer), http.StatusOK, "ok"},
		} {
			request := httptest.NewRequest(http.MethodGet, "/api/v1/"+path, nil)
			request = request.WithContext(iam.WithPrincipal(request.Context(), tc.principal))
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			assertCode(t, response, tc.status, tc.code)
		}
	}
}

func TestDesignFailureForbiddenResponse(t *testing.T) {
	handler := New(Services{})
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"flow", flowregistry.ErrForbidden},
		{"worknode", stageregistry.ErrForbidden},
		{"wrapped-flow", fmt.Errorf("design apply: %w", flowregistry.ErrForbidden)},
		{"wrapped-worknode", fmt.Errorf("design apply: %w", stageregistry.ErrForbidden)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := authorizedRequest(t, http.MethodPost, "/api/v1/flow/design-apply-changes", nil, "workspace-a", true)
			response := httptest.NewRecorder()
			handler.designFailure(response, request, tc.err)
			assertCode(t, response, http.StatusForbidden, "auth.forbidden")
		})
	}
}
