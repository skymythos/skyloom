package workspaceagent_test

import (
	"encoding/json"
	"errors"
	"path"
	"strings"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestProjectRepositoryDirectoryNamesUseCanonicalRemoteAndNormalizeDefault(t *testing.T) {
	for _, name := range []string{"", "MyRepo", ".github", "_Repo", "-Repo", strings.Repeat("N", 128)} {
		t.Run(name, func(t *testing.T) {
			app, repository, resolver, principal := bindingCoverageApplication(t)
			resolver.canonical = "https://git.example/Owner/MyRepo.git"
			repository.result = json.RawMessage(`{"id":"project-a","workspaceId":"workspace-a","repositories":[]}`)
			input := api.RepositoryBinding{ConnectorID: "company", RepositoryURL: "https://git.example/forged/input.git", Directory: "forged/override", DirectoryName: name}
			if _, err := app.ProjectOperation(t.Context(), principal, projectCreateInput(t, []api.RepositoryBinding{input})); err != nil {
				t.Fatal(err)
			}
			var saved api.Project
			if err := json.Unmarshal(repository.requests[0].Value, &saved); err != nil {
				t.Fatal(err)
			}
			want := name
			if want == "" {
				want = "MyRepo"
			}
			binding := saved.Repositories[0]
			if path.Base(binding.Directory) != want || binding.RepositoryURL != resolver.canonical || !strings.HasPrefix(binding.Directory, "repo-") {
				t.Fatalf("binding=%+v", binding)
			}
			if name == "MyRepo" && binding.DirectoryName != "" {
				t.Fatalf("explicit default was not normalized: %+v", binding)
			}
			first := string(repository.requests[0].Value)
			if name == "MyRepo" {
				input.DirectoryName = ""
			}
			if _, err := app.ProjectOperation(t.Context(), principal, projectCreateInput(t, []api.RepositoryBinding{input})); err != nil || string(repository.requests[1].Value) != first {
				t.Fatalf("replay changed normalized project: %v", err)
			}
		})
	}
}

func TestQuickChatRepositoryDirectoryNamesPersistAndReplay(t *testing.T) {
	for _, name := range []string{"", "MyRepo", ".github", "_Repo", "-Repo"} {
		t.Run(name, func(t *testing.T) {
			app, _, resolver, principal := bindingCoverageApplication(t)
			resolver.canonical = "https://git.example/Owner/MyRepo.git"
			request := workspaceagent.PrepareConversationRequest{WorkspaceID: "workspace-a", IdempotencyKey: "alias-replay", Repositories: []api.RepositoryBinding{{ConnectorID: "company", RepositoryURL: resolver.canonical, DirectoryName: name}}}
			created, err := app.PrepareConversation(t.Context(), principal, request)
			if err != nil {
				t.Fatal(err)
			}
			want := name
			if want == "" {
				want = "MyRepo"
			}
			if path.Base(created.Conversation.Repositories[0].Directory) != want {
				t.Fatalf("repositories=%+v", created.Conversation.Repositories)
			}
			if name == "MyRepo" {
				request.Repositories[0].DirectoryName = ""
			}
			replayed, err := app.PrepareConversation(t.Context(), principal, request)
			if err != nil || replayed.Conversation.ID != created.Conversation.ID || len(app.RepositoryCloneJobsForTest().(*memoryCloneJobs).jobs) != 1 {
				t.Fatalf("replay=%+v err=%v", replayed, err)
			}
			request.Repositories[0].DirectoryName = "different"
			if _, err := app.PrepareConversation(t.Context(), principal, request); !errors.Is(err, workspaceagent.ErrConflict) {
				t.Fatalf("changed alias replay=%v", err)
			}
		})
	}
}

func TestRepositoryDirectoryAliasCanReplaceInvalidDefaultName(t *testing.T) {
	app, _, resolver, principal := bindingCoverageApplication(t)
	resolver.canonical = "https://git.example/Owner/Remote%20Repo.git"
	request := workspaceagent.PrepareConversationRequest{WorkspaceID: "workspace-a", IdempotencyKey: "encoded-remote-name", Repositories: []api.RepositoryBinding{{ConnectorID: "company", RepositoryURL: resolver.canonical, DirectoryName: "Alias"}}}
	created, err := app.PrepareConversation(t.Context(), principal, request)
	if err != nil || created.Conversation.Repositories[0].DirectoryName != "Alias" || path.Base(created.Conversation.Repositories[0].Directory) != "Alias" {
		t.Fatalf("alias did not replace invalid default: %+v err=%v", created, err)
	}
}

func TestCreationRepositoryDirectoryNamesRejectUnsafeLeaves(t *testing.T) {
	for _, name := range []string{".", "..", ".git", ".fusion", "repo/name", `repo\name`, " repo", "repo ", "repo\tname", "repo\x00name", strings.Repeat("N", 129)} {
		t.Run(name, func(t *testing.T) {
			app, repository, resolver, principal := bindingCoverageApplication(t)
			bindings := []api.RepositoryBinding{{ConnectorID: "company", RepositoryURL: resolver.canonical, DirectoryName: name}}
			if _, err := app.ProjectOperation(t.Context(), principal, projectCreateInput(t, bindings)); !errors.Is(err, workspaceagent.ErrInvalid) || len(repository.requests) != 0 {
				t.Fatalf("project persisted unsafe alias: %v", err)
			}
			if _, err := app.PrepareConversation(t.Context(), principal, workspaceagent.PrepareConversationRequest{WorkspaceID: "workspace-a", IdempotencyKey: "invalid-name", Repositories: bindings}); !errors.Is(err, workspaceagent.ErrInvalid) {
				t.Fatalf("Quick Chat accepted unsafe alias: %v", err)
			}
			if len(app.RepositoryCloneJobsForTest().(*memoryCloneJobs).jobs) != 0 {
				t.Fatal("invalid alias queued a clone")
			}
		})
	}
}
