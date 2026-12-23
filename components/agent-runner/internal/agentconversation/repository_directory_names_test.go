package agentconversation

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestRepositoryDirectoryAliasesPersistForProjectSingleAndThread(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"MyRepo", ".github", "_Repo", "-Repo"} {
		t.Run(name, func(t *testing.T) {
			s := openTest(t)
			binding := api.RepositoryBinding{ConnectorID: "company", RepositoryURL: "https://git.example/Owner/MyRepo.git", Provider: "github", FullName: "Owner/MyRepo", Directory: "repo-1111111111111111/" + name, DirectoryName: name}
			project := sessionCreationProject(t, s, "project", []api.RepositoryBinding{binding})
			parent, err := s.Prepare(t.Context(), sessionCreationConversation("main", project.ID))
			if err != nil {
				t.Fatal(err)
			}
			s.SetThreadWorkspace(&threadWorkspaceStub{})
			thread := createThreadFixture(t, s, threadCreateRequest(project, parent, "child"))
			if len(thread.Repositories) != 1 || thread.Repositories[0].Path != binding.Directory || thread.Repositories[0].Name != name {
				t.Fatalf("thread discarded alias: %+v", thread)
			}
			c := sessionCreationConversation("single", "")
			c.Repositories = []api.RepositoryBinding{binding}
			for range 2 {
				saved, err := s.Prepare(t.Context(), c)
				if err != nil || saved.Repositories[0] != binding {
					t.Fatalf("single alias replay=%+v err=%v", saved, err)
				}
			}
		})
	}
}

func TestRepositoryBindingsRejectUnsafeNamesAtStoreBoundary(t *testing.T) {
	t.Parallel()
	for _, name := range []string{".", "..", ".git", ".fusion", "repo name", `repo\name`, "Repo\x00Name", strings.Repeat("N", 129)} {
		t.Run(name, func(t *testing.T) {
			s := openTest(t)
			binding := sessionCreationBindings()[0]
			binding.Directory += "/" + name
			binding.DirectoryName = name
			p := api.Project{ID: "invalid-project", WorkspaceID: "workspace", UserID: "owner", Name: "Project", RootPath: filepath.Join(t.TempDir(), "managed"), Repositories: []api.RepositoryBinding{binding}}
			if _, err := s.ProjectOperation(t.Context(), api.Request{Operation: "project.create", WorkspaceID: p.WorkspaceID, ProjectID: p.ID, IdempotencyKey: "invalid-create", Value: encode(p)}); !errors.Is(err, ErrInvalid) {
				t.Fatalf("project accepted unsafe alias: %v", err)
			}
			c := sessionCreationConversation("single", "")
			c.Repositories = p.Repositories
			if _, err := s.Prepare(t.Context(), c); !errors.Is(err, ErrInvalid) {
				t.Fatalf("single accepted unsafe alias: %v", err)
			}
		})
	}
	binding := sessionCreationBindings()[0]
	binding.Directory += "/MyRepo"
	binding.DirectoryName = "different"
	if validRepositoryBinding(binding) {
		t.Fatal("binding alias disagrees with trusted directory")
	}
}

func TestThreadRepositoryPathsPermitGitHubAndRejectMetadataSegments(t *testing.T) {
	t.Parallel()
	for _, relative := range []string{"repo-1111111111111111/.github", "nested/_Repo", "nested/-Repo"} {
		if !validThreadRepository(relative) {
			t.Fatalf("valid thread path rejected: %q", relative)
		}
	}
	for _, relative := range []string{"repo/.git", ".fusion/repo", "repo/../outside", "nested/repo name"} {
		if validThreadRepository(relative) {
			t.Fatalf("unsafe thread path accepted: %q", relative)
		}
	}
}
