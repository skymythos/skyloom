package agentconversation

import (
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func sessionCreationProject(t *testing.T, s *Store, kind string, bindings []api.RepositoryBinding) api.Project {
	t.Helper()
	p := api.Project{ID: kind + "-project", UserID: "owner", WorkspaceID: "workspace", Name: "逻辑名称", Kind: kind, RootPath: filepath.Join(t.TempDir(), "managed"), Repositories: bindings}
	got, err := s.ProjectOperation(t.Context(), api.Request{Operation: "project.create", WorkspaceID: p.WorkspaceID, ProjectID: p.ID, IdempotencyKey: "create-" + p.ID, Value: encode(p)})
	if err != nil {
		t.Fatal(err)
	}
	return got.(api.Project)
}
func sessionCreationConversation(id, project string) api.Conversation {
	c := fixture(id).Conversation
	c.ProjectID = project
	c.EnvironmentGeneration = 7
	return c
}
func sessionCreationBindings() []api.RepositoryBinding {
	return []api.RepositoryBinding{{ConnectorID: "company", RepositoryURL: "https://git.example/team/first.git", Provider: "github", FullName: "team/first", Directory: "repo-1111111111111111"}, {ConnectorID: "company", RepositoryURL: "https://git.example/team/second.git", Provider: "github", FullName: "team/second", Directory: "repo-2222222222222222"}}
}

func TestProjectCreationReplaysLegacyRepositoryDirectory(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p := api.Project{ID: "legacy-project", UserID: "owner", WorkspaceID: "workspace", Name: "Project", RootPath: filepath.Join(t.TempDir(), "managed"), Repositories: sessionCreationBindings()}
	request := api.Request{Operation: "project.create", WorkspaceID: p.WorkspaceID, ProjectID: p.ID, IdempotencyKey: "legacy-create", Value: encode(p)}
	if _, err := s.ProjectOperation(t.Context(), request); err != nil {
		t.Fatal(err)
	}
	p.Repositories[0].Directory += "/first"
	p.Repositories[1].Directory += "/second"
	request.Value = encode(p)
	value, err := s.ProjectOperation(t.Context(), request)
	if err != nil || value.(api.Project).Repositories[0].Directory != "repo-1111111111111111" {
		t.Fatalf("legacy replay=%+v err=%v", value, err)
	}
	p.Name = "changed"
	request.Value = encode(p)
	if _, err := s.ProjectOperation(t.Context(), request); !errors.Is(err, ErrConflict) {
		t.Fatalf("changed request accepted: %v", err)
	}
}

func TestProjectPrepareConcurrentCallsUseOneMainIncludingRepository(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"project", "", "repository"} {
		t.Run("kind="+kind, func(t *testing.T) { testProjectPrepareConcurrentCalls(t, kind) })
	}
}

func testProjectPrepareConcurrentCalls(t *testing.T, kind string) {
	t.Helper()
	s := openTest(t)
	project := sessionCreationProject(t, s, kind, nil)
	results := make(chan api.Conversation, 12)
	failures := make(chan error, 12)
	var workers sync.WaitGroup
	for i := range 12 {
		workers.Go(func() {
			c, err := s.Prepare(t.Context(), sessionCreationConversation(fmt.Sprintf("main-%d", i), project.ID))
			if err != nil {
				failures <- err
				return
			}
			results <- c
		})
	}
	workers.Wait()
	close(results)
	close(failures)
	for err := range failures {
		t.Fatal(err)
	}
	mainID := ""
	for c := range results {
		if mainID == "" {
			mainID = c.ID
		}
		if c.ID != mainID {
			t.Fatalf("duplicate main %s / %s", mainID, c.ID)
		}
	}
	got, err := s.ProjectOperation(t.Context(), api.Request{Operation: "project.get", WorkspaceID: "workspace", ProjectID: project.ID})
	if err != nil || got.(api.Project).MainConversationID != mainID {
		t.Fatalf("main binding: %+v %v", got, err)
	}
	if err = s.Delete(t.Context(), "workspace", mainID); !errors.Is(err, ErrConflict) {
		t.Fatalf("deleted main: %v", err)
	}
	// 保持旧客户端的 prepare → bind 流程幂等。
	_, err = s.ProjectOperation(t.Context(), api.Request{Operation: "project.main.bind", WorkspaceID: "workspace", ProjectID: project.ID, IdempotencyKey: "legacy-bind", Value: encode(map[string]string{"conversationId": mainID})})
	if err != nil {
		t.Fatal(err)
	}

}

func TestSingleRepositoryBindingsPersistWithoutCreatingProjectAndConflictOnReplay(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	c := sessionCreationConversation("single", "")
	c.Repositories = sessionCreationBindings()
	saved, err := s.Prepare(t.Context(), c)
	if err != nil || saved.ProjectID != "" || len(saved.Repositories) != 2 {
		t.Fatalf("single: %+v %v", saved, err)
	}
	changed := c
	changed.Repositories = append([]api.RepositoryBinding(nil), c.Repositories...)
	changed.Repositories[0].ConnectorID = "other"
	if _, err = s.Prepare(t.Context(), changed); !errors.Is(err, ErrConflict) {
		t.Fatalf("changed replay: %v", err)
	}
	root := s.root
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	detail, err := reopened.Detail(t.Context(), "workspace", c.ID)
	if err != nil || detail.Conversation.ProjectID != "" || len(detail.Conversation.Repositories) != 2 {
		t.Fatalf("reopen: %+v %v", detail, err)
	}
}

func TestNewProjectThreadInheritsRepositoryBindings(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	project := sessionCreationProject(t, s, "project", sessionCreationBindings())
	parent, err := s.Prepare(t.Context(), sessionCreationConversation("main", project.ID))
	if err != nil {
		t.Fatal(err)
	}
	s.SetThreadWorkspace(&threadWorkspaceStub{})
	thread := createThreadFixture(t, s, threadCreateRequest(project, parent, "child"))
	if len(thread.Repositories) != 2 || len(thread.Context.Project.Repositories) != 2 || thread.Repositories[0].Path != project.Repositories[0].Directory {
		t.Fatalf("inheritance: %+v", thread)
	}
}
