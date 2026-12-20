package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type bindingProjectAuthority struct {
	*chattest.MemoryRepository
	requests []api.Request
	result   json.RawMessage
	err      error
}

func (r *bindingProjectAuthority) CallProject(_ context.Context, _ string, q api.Request) (json.RawMessage, error) {
	r.requests = append(r.requests, q)
	return r.result, r.err
}

type canonicalBindingAuthority struct {
	creationBindingResolver
	calls     []api.RepositoryBinding
	canonical string
}

func (r *canonicalBindingAuthority) ResolveRepositoryBinding(_ context.Context, p iam.Principal, b api.RepositoryBinding) (api.RepositoryBinding, error) {
	r.calls = append(r.calls, b)
	if p.SubjectID != "user-a" {
		return api.RepositoryBinding{}, workspaceagent.ErrForbidden
	}
	return api.RepositoryBinding{ConnectorID: b.ConnectorID, RepositoryURL: r.canonical, FullName: "team/canonical", Provider: "gitlab"}, nil
}
func bindingCoverageApplication(t *testing.T) (*workspaceagent.Application, *bindingProjectAuthority, *canonicalBindingAuthority, iam.Principal) {
	t.Helper()
	repository := &bindingProjectAuthority{MemoryRepository: chattest.NewMemoryRepository()}
	turns, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	resolver := &canonicalBindingAuthority{canonical: "https://git.example/team/canonical.git"}
	return workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: turns, Workspace: &fakeConversationWorkspace{}, AgentSessions: workspaceagent.BuiltinAgentSessionResolver{}, RepositoryCredentials: resolver, RepositoryCloneJobs: &memoryCloneJobs{}}), repository, resolver, iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
}
func projectCreateInput(t *testing.T, bindings []api.RepositoryBinding) api.Request {
	t.Helper()
	value, err := json.Marshal(api.Project{ID: "project-a", WorkspaceID: "workspace-a", Repositories: bindings})
	if err != nil {
		t.Fatal(err)
	}
	return api.Request{Operation: "project.create", WorkspaceID: "workspace-a", ProjectID: "project-a", IdempotencyKey: "same-create-key", Value: value}
}

func TestProjectCreationRejectsUnresolvedBindingsBeforePersistence(t *testing.T) {
	cases := []struct {
		name     string
		bindings []api.RepositoryBinding
		prepare  func(*workspaceagent.Application)
		want     error
	}{
		{name: "too many repositories", bindings: make([]api.RepositoryBinding, 21), want: workspaceagent.ErrInvalid},
		{name: "empty connector", bindings: []api.RepositoryBinding{{RepositoryURL: "https://git.example/team/repo"}}, want: workspaceagent.ErrInvalid},
		{name: "empty URL", bindings: []api.RepositoryBinding{{ConnectorID: "git"}}, want: workspaceagent.ErrInvalid},
		{name: "credential resolver absent", bindings: []api.RepositoryBinding{{ConnectorID: "git", RepositoryURL: "https://git.example/team/repo"}}, prepare: func(a *workspaceagent.Application) { (*a.RepositoryCredentialsPtrForTest()) = nil }, want: workspaceagent.ErrCapabilityUnavailable},
		{name: "clone queue absent", bindings: []api.RepositoryBinding{{ConnectorID: "git", RepositoryURL: "https://git.example/team/repo"}}, prepare: func(a *workspaceagent.Application) { (*a.RepositoryCloneJobsPtrForTest()) = nil }, want: workspaceagent.ErrCapabilityUnavailable},
		{name: "canonical duplicate", bindings: []api.RepositoryBinding{{ConnectorID: "git", RepositoryURL: "git@git.example:team/repo"}, {ConnectorID: "git", RepositoryURL: "https://git.example/team/repo.git"}}, want: workspaceagent.ErrInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app, repository, _, principal := bindingCoverageApplication(t)
			if tc.prepare != nil {
				tc.prepare(app)
			}
			if _, err := app.ProjectOperation(t.Context(), principal, projectCreateInput(t, tc.bindings)); !errors.Is(err, tc.want) {
				t.Fatalf("rejection=%v want %v", err, tc.want)
			}
			if len(repository.requests) != 0 {
				t.Fatalf("invalid binding persisted: %+v", repository.requests)
			}
		})
	}
}

func TestProjectCreationPassesOnlyCanonicalBindingsAndPropagatesQueueFailure(t *testing.T) {
	app, repository, resolver, principal := bindingCoverageApplication(t)
	binding := api.RepositoryBinding{ConnectorID: "company", RepositoryURL: "git@git.example:team/input.git", FullName: "forged", Provider: "forged", Directory: "forged"}
	repository.result = json.RawMessage(`{"id":"project-a","workspaceId":"workspace-a","repositories":[]}`)
	if _, err := app.ProjectOperation(t.Context(), principal, projectCreateInput(t, []api.RepositoryBinding{binding})); err != nil {
		t.Fatal(err)
	}
	var saved api.Project
	if err := json.Unmarshal(repository.requests[0].Value, &saved); err != nil {
		t.Fatal(err)
	}
	if len(saved.Repositories) != 1 || saved.Repositories[0].RepositoryURL != resolver.canonical || saved.Repositories[0].Provider != "gitlab" || !strings.HasPrefix(saved.Repositories[0].Directory, "repo-") {
		t.Fatalf("forged binding persisted: %+v", saved.Repositories)
	}
	if repository.requests[0].IdempotencyKey != "same-create-key" {
		t.Fatal("creation lost retry identity")
	}
	repository.result, _ = json.Marshal(api.Project{ID: "project-a", WorkspaceID: "workspace-a", Repositories: saved.Repositories})
	(*app.RepositoryCloneJobsPtrForTest()) = &creationFailQueue{memoryCloneJobs: &memoryCloneJobs{}, fail: true}
	if _, err := app.ProjectOperation(t.Context(), principal, projectCreateInput(t, []api.RepositoryBinding{binding})); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
		t.Fatalf("queue failure reported success: %v", err)
	}
}

func TestProjectCreationRejectsMalformedRemoteRecordsAndPrepareScopeConflict(t *testing.T) {
	app, repository, _, principal := bindingCoverageApplication(t)
	request := projectCreateInput(t, nil)
	request.Value = json.RawMessage(`{`)
	if _, err := app.ProjectOperation(t.Context(), principal, request); !errors.Is(err, workspaceagent.ErrInvalid) || len(repository.requests) != 0 {
		t.Fatalf("invalid JSON persisted: %v", err)
	}
	request = projectCreateInput(t, nil)
	repository.result = json.RawMessage(`{`)
	if _, err := app.ProjectOperation(t.Context(), principal, request); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("malformed runtime record reported success: %v", err)
	}
	repository.err = workspaceagent.ErrAgentServerUnavailable
	if _, err := app.ProjectOperation(t.Context(), principal, request); !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
		t.Fatalf("runtime failure lost: %v", err)
	}
	_, err := app.PrepareConversation(t.Context(), principal, workspaceagent.PrepareConversationRequest{WorkspaceID: "workspace-a", ProjectID: "project-a", IdempotencyKey: "prepare", Repositories: []api.RepositoryBinding{{ConnectorID: "git", RepositoryURL: "https://git.example/team/repo"}}})
	if !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("project and personal repositories mixed: %v", err)
	}
}
