package taskruntime

import (
	"context"
	"net/http"
	"strings"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type projectAssociationHTTPStub struct {
	*chatFilesStub
	calls []workspaceagent.ProjectRepositoryAssociationRequest
	err   error
}

func (s *projectAssociationHTTPStub) SetProjectRepositoryAssociation(_ context.Context, owner identity.Principal, value workspaceagent.ProjectRepositoryAssociationRequest) (api.Project, error) {
	if owner.SubjectID != "user-1" {
		return api.Project{}, workspaceagent.ErrForbidden
	}
	s.calls = append(s.calls, value)
	return api.Project{ID: value.ProjectID, WorkspaceID: value.WorkspaceID}, s.err
}

func TestProjectAssociationHTTPUsesCheckedApplicationBoundary(t *testing.T) {
	stub := &projectAssociationHTTPStub{chatFilesStub: &chatFilesStub{}}
	handler := New(Services{Chat: stub})
	for _, associated := range []string{"true", "false"} {
		value := `{"workspaceId":"w","projectId":"p","repositoryPath":"frontend","associated":` + associated + `,"expectedRevision":3}`
		w := callThreadHTTP(handler, http.MethodPost, "project-repository-association", value, "association-"+associated)
		if w.Code != 200 {
			t.Fatalf("association %d %s", w.Code, w.Body.String())
		}
		request := stub.calls[len(stub.calls)-1]
		if request.RepositoryPath != "frontend" || request.ExpectedRevision != 3 || request.Associated != (associated == "true") || request.IdempotencyKey != "association-"+associated {
			t.Fatalf("request %+v", request)
		}
	}
	stub.err = workspaceagent.ErrConflict
	w := callThreadHTTP(handler, http.MethodPost, "project-repository-association", `{"workspaceId":"w","projectId":"p","repositoryPath":"frontend","associated":false,"expectedRevision":3}`, "stale")
	if w.Code != 409 {
		t.Fatalf("stale %d %s", w.Code, w.Body.String())
	}
}

func TestProjectAssociationHTTPRequiresExplicitChoiceRevisionAndScope(t *testing.T) {
	stub := &projectAssociationHTTPStub{chatFilesStub: &chatFilesStub{}}
	handler := New(Services{Chat: stub})
	valid := `{"workspaceId":"w","projectId":"p","repositoryPath":"frontend","associated":false,"expectedRevision":3}`
	for _, test := range []struct {
		body, key string
		status    int
	}{
		{valid, "", 400},
		{strings.Replace(valid, `,"associated":false`, ``, 1), "k", 400},
		{strings.Replace(valid, `"expectedRevision":3`, `"expectedRevision":0`, 1), "k", 400},
		{strings.Replace(valid, `"repositoryPath":"frontend"`, `"repositoryPath":""`, 1), "k", 400},
		{strings.Replace(valid, `"workspaceId":"w"`, `"workspaceId":"other"`, 1), "k", 403},
		{strings.Replace(valid, `"associated":false`, `"associated":false,"rootPath":"/outside"`, 1), "k", 400},
	} {
		w := callThreadHTTP(handler, http.MethodPost, "project-repository-association", test.body, test.key)
		if w.Code != test.status {
			t.Fatalf("rejected %d want %d %s", w.Code, test.status, w.Body.String())
		}
	}
	if len(stub.calls) != 0 {
		t.Fatal("invalid association reached application")
	}
}
