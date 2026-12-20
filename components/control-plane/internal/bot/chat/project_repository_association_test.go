package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type projectAssociationAuthority struct {
	*chattest.MemoryRepository
	project  api.Project
	requests []api.Request
	response map[string]json.RawMessage
	err      error
}

func (r *projectAssociationAuthority) CallProject(_ context.Context, user string, request api.Request) (json.RawMessage, error) {
	r.requests = append(r.requests, request)
	if r.err != nil {
		return nil, r.err
	}
	if user != r.project.UserID || request.ProjectID != r.project.ID || request.WorkspaceID != r.project.WorkspaceID {
		return nil, workspaceagent.ErrNotFound
	}
	if raw, ok := r.response[request.Operation]; ok {
		return raw, nil
	}
	return json.Marshal(r.project)
}

type associationWorkspaceWithoutList struct {
	workspaceagent.ConversationWorkspaceService
}

type projectAssociationWorkspace struct {
	workspaceagent.ConversationWorkspaceService
	list  conversationworkspace.RepositoryList
	err   error
	calls int
}

func (w *projectAssociationWorkspace) ListProjectRepositories(_ context.Context, _ iam.Principal, _, _ string) (conversationworkspace.RepositoryList, error) {
	w.calls++
	return w.list, w.err
}

func associationApplication() (*workspaceagent.Application, *projectAssociationAuthority, *projectAssociationWorkspace, iam.Principal) {
	principal := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	authority := &projectAssociationAuthority{MemoryRepository: chattest.NewMemoryRepository(), project: api.Project{ID: "project-a", WorkspaceID: "workspace-a", UserID: "user-a", Revision: 1, DetachedRepositories: []string{"repo-a"}}, response: map[string]json.RawMessage{}}
	workspace := &projectAssociationWorkspace{list: conversationworkspace.RepositoryList{Repositories: []conversationworkspace.Repository{{Path: "repo-a", Name: "repo-a"}, {Path: "repo-b", Name: "repo-b"}}}}
	application := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: workspaceagent.NewServiceForTest(workspaceagent.TestService{Repository: authority}), Workspace: workspace})
	return application, authority, workspace, principal
}

func TestProjectRepositoryAssociationUsesActualCheckoutAndPreservesFullList(t *testing.T) {
	application, authority, workspace, principal := associationApplication()
	list, err := application.ListProjectRepositories(t.Context(), principal, "workspace-a", "project-a")
	if err != nil || len(list.Repositories) != 2 || !reflect.DeepEqual(list.DetachedRepositories, []string{"repo-a"}) {
		t.Fatalf("project list filtered actual checkout=%+v %v", list, err)
	}
	request := workspaceagent.ProjectRepositoryAssociationRequest{WorkspaceID: "workspace-a", ProjectID: "project-a", RepositoryPath: "repo-a", Associated: true, ExpectedRevision: 1, IdempotencyKey: "restore"}
	authority.response["project.repository.associate"], _ = json.Marshal(api.Project{ID: "project-a", WorkspaceID: "workspace-a", UserID: "user-a", Revision: 2})
	project, err := application.SetProjectRepositoryAssociation(t.Context(), principal, request)
	if err != nil || project.Revision != 2 || workspace.calls != 2 {
		t.Fatalf("restore excluded checkout=%+v %v", project, err)
	}
	last := authority.requests[len(authority.requests)-1]
	var input api.ProjectRepositoryAssociation
	if json.Unmarshal(last.Value, &input) != nil || last.Operation != "project.repository.associate" || last.IdempotencyKey != "restore" || input.RepositoryPath != request.RepositoryPath || !input.Associated || input.ExpectedRevision != 1 {
		t.Fatalf("wrong command=%+v %+v", last, input)
	}
	request.RepositoryPath, request.Associated, request.IdempotencyKey = "repo-b", false, "detach"
	if _, err = application.SetProjectRepositoryAssociation(t.Context(), principal, request); err != nil {
		t.Fatalf("detach=%v", err)
	}
	last = authority.requests[len(authority.requests)-1]
	if json.Unmarshal(last.Value, &input) != nil || input.Associated {
		t.Fatalf("detach payload=%s", last.Value)
	}
	if len(workspace.list.Repositories) != 2 {
		t.Fatal("checkout list mutated")
	}
}

func TestProjectRepositoryAssociationRejectsMissingAmbiguousOrUnavailableCheckout(t *testing.T) {
	for _, test := range []struct {
		name                 string
		list                 conversationworkspace.RepositoryList
		workspaceError, want error
	}{
		{name: "missing", list: conversationworkspace.RepositoryList{}, want: workspaceagent.ErrNotFound},
		{name: "truncated", list: conversationworkspace.RepositoryList{Truncated: true}, want: workspaceagent.ErrAgentServerUnavailable},
		{name: "collision", list: conversationworkspace.RepositoryList{Repositories: []conversationworkspace.Repository{{Path: "repo-a"}, {Path: "repo-a"}}}, want: workspaceagent.ErrConflict},
		{name: "unavailable", workspaceError: conversationworkspace.ErrUnavailable, want: conversationworkspace.ErrUnavailable},
	} {
		t.Run(test.name, func(t *testing.T) {
			application, authority, workspace, principal := associationApplication()
			workspace.list, workspace.err = test.list, test.workspaceError
			_, err := application.SetProjectRepositoryAssociation(t.Context(), principal, workspaceagent.ProjectRepositoryAssociationRequest{WorkspaceID: "workspace-a", ProjectID: "project-a", RepositoryPath: "repo-a", ExpectedRevision: 1, IdempotencyKey: "association"})
			if !errors.Is(err, test.want) {
				t.Fatalf("error=%v want %v", err, test.want)
			}
			for _, request := range authority.requests {
				if request.Operation == "project.repository.associate" {
					t.Fatal("unverified checkout reached mutation")
				}
			}
		})
	}
}

func TestProjectRepositoryAssociationKeepsSameNamesIndependent(t *testing.T) {
	application, authority, workspace, principal := associationApplication()
	paths := []string{"repo-0123456789abcdef/MyRepo", "repo-fedcba9876543210/MyRepo"}
	workspace.list = conversationworkspace.RepositoryList{Repositories: []conversationworkspace.Repository{{Path: paths[0], Name: "MyRepo"}, {Path: paths[1], Name: "MyRepo"}}}
	for index, path := range paths {
		request := workspaceagent.ProjectRepositoryAssociationRequest{WorkspaceID: "workspace-a", ProjectID: "project-a", RepositoryPath: path, Associated: index == 0, ExpectedRevision: 1, IdempotencyKey: path}
		if _, err := application.SetProjectRepositoryAssociation(t.Context(), principal, request); err != nil {
			t.Fatalf("associate %s: %v", path, err)
		}
		last := authority.requests[len(authority.requests)-1]
		var input api.ProjectRepositoryAssociation
		if json.Unmarshal(last.Value, &input) != nil || input.RepositoryPath != path || input.Associated != request.Associated {
			t.Fatalf("wrong association: %+v", last)
		}
	}
}

func TestProjectRepositoryAssociationGuardsScopeArchivePayloadAndAuthorityFailures(t *testing.T) {
	application, authority, workspace, principal := associationApplication()
	base := workspaceagent.ProjectRepositoryAssociationRequest{WorkspaceID: "workspace-a", ProjectID: "project-a", RepositoryPath: "repo-a", ExpectedRevision: 1, IdempotencyKey: "association"}
	for _, repository := range []string{"", "../outside", "repositories/repo-a", "a\\b", "a\nb"} {
		request := base
		request.RepositoryPath = repository
		if _, err := application.SetProjectRepositoryAssociation(t.Context(), principal, request); !errors.Is(err, workspaceagent.ErrInvalid) {
			t.Fatalf("invalid %q=%v", repository, err)
		}
	}
	if workspace.calls != 0 || len(authority.requests) != 0 {
		t.Fatal("invalid input reached external boundary")
	}
	request := base
	request.WorkspaceID = "foreign"
	if _, err := application.SetProjectRepositoryAssociation(t.Context(), principal, request); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("scope=%v", err)
	}
	authority.project.Archived = true
	if _, err := application.SetProjectRepositoryAssociation(t.Context(), principal, base); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("archive=%v", err)
	}
	authority.project.Archived = false
	authority.err = workspaceagent.ErrAgentServerUnavailable
	if _, err := application.SetProjectRepositoryAssociation(t.Context(), principal, base); !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
		t.Fatalf("authority=%v", err)
	}
	authority.err = nil
	for _, response := range []json.RawMessage{json.RawMessage(`{`), json.RawMessage(`{"id":"foreign","workspaceId":"workspace-a"}`)} {
		authority.response["project.get"] = response
		if _, err := application.SetProjectRepositoryAssociation(t.Context(), principal, base); !errors.Is(err, workspaceagent.ErrInvalid) {
			t.Fatalf("malformed project=%v", err)
		}
	}
	delete(authority.response, "project.get")
	authority.response["project.repository.associate"] = json.RawMessage(`{`)
	if _, err := application.SetProjectRepositoryAssociation(t.Context(), principal, base); !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
		t.Fatalf("malformed mutation=%v", err)
	}
	(*application.WorkspacePtrForTest()) = nil
	if _, err := application.SetProjectRepositoryAssociation(t.Context(), principal, base); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
		t.Fatalf("missing runtime=%v", err)
	}
	(*application.WorkspacePtrForTest()) = &associationWorkspaceWithoutList{ConversationWorkspaceService: workspace}
	if _, err := application.SetProjectRepositoryAssociation(t.Context(), principal, base); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
		t.Fatalf("unsupported runtime=%v", err)
	}
	(*application.WorkspacePtrForTest()) = nil
	if _, err := application.ListProjectRepositories(t.Context(), principal, "workspace-a", "project-a"); !errors.Is(err, conversationworkspace.ErrUnavailable) {
		t.Fatalf("missing list runtime=%v", err)
	}
}
