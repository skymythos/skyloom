package workflow

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestWorkspaceMemberWritesWorkflowResources(t *testing.T) {
	for _, resource := range []struct{ kind, spec string }{
		{"flow", `{"title":"Flow","worknodes":[{"id":"work","title":"Work","kind":"generated","employee":{"id":"own"},"model":"","outputs":["result"]}]}`},
		{"worknode", `{"title":"Review","employee":{"id":"own"},"model":"","unitGate":"contract-check","timeout":"PT30M","prompt":""}`},
	} {
		t.Run(resource.kind, func(t *testing.T) {
			worknodes := stageregistry.NewMemory()
			handler := New(Services{Flows: flowregistry.NewMemory(), WorkNodes: worknodes, Dependencies: NewDependencyValidator(nil, worknodes, nil), Employees: authorizedEmployee})
			for _, command := range []struct{ action, body string }{
				{"save-draft", `{"workspaceId":"workspace-a","name":"shared","expectedRevision":0,"spec":` + resource.spec + `}`},
				{"save-draft", `{"workspaceId":"workspace-a","name":"shared","expectedRevision":1,"spec":` + resource.spec + `}`},
				{"delete", `{"workspaceId":"workspace-a","name":"shared","expectedDraftRevision":2,"expectedTagRevision":2}`},
			} {
				request := authorizedRequest(t, http.MethodPost, "/api/v1/"+resource.kind+"/"+command.action, []byte(command.body), "workspace-a", false)
				request = request.WithContext(iam.WithPrincipal(request.Context(), iam.Principal{SubjectID: "member", Memberships: []iam.Membership{{WorkspaceID: "workspace-a", Role: iam.WorkspaceMember}}}))
				recorder := httptest.NewRecorder()
				handler.ServeHTTP(recorder, request)
				assertCode(t, recorder, http.StatusOK, "ok")
			}
		})
	}
}

func TestWorkflowWritesRejectViewerAndForeignMembership(t *testing.T) {
	handler := New(Services{Flows: flowregistry.NewMemory(), WorkNodes: stageregistry.NewMemory()})
	for _, actor := range []iam.Principal{
		{SubjectID: "viewer", Memberships: []iam.Membership{{WorkspaceID: "workspace-a", Role: iam.WorkspaceViewer}}},
		{SubjectID: "foreign", Memberships: []iam.Membership{{WorkspaceID: "workspace-b", Role: iam.WorkspaceAdmin}}},
	} {
		for _, kind := range []string{"flow", "worknode"} {
			request := httptest.NewRequest(http.MethodPost, "/api/v1/"+kind+"/delete", strings.NewReader(`{"workspaceId":"workspace-a","name":"shared","expectedDraftRevision":1,"expectedTagRevision":1}`))
			request.Header.Set("Content-Type", "application/json")
			request = request.WithContext(iam.WithPrincipal(request.Context(), actor))
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			assertCode(t, recorder, http.StatusForbidden, "auth.forbidden")
		}
	}
}
