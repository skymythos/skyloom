package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type threadSyncCredentials struct {
	calls []string
	err   error
}

func (r *threadSyncCredentials) ResolveRepositoryCloneCredential(_ context.Context, user, remote, connector string) (conversationworkspace.RepositoryCloneCredential, error) {
	r.calls = append(r.calls, user+":"+remote+":"+connector)
	return conversationworkspace.RepositoryCloneCredential{Username: "oauth2", Token: "personal-" + connector}, r.err
}

type threadSyncFixture struct {
	*threadToolFixture
	credentials *threadSyncCredentials
	bodies      chan map[string]string
	actual      conversationworkspace.RepositoryList
	failure     string
}

func newThreadSyncFixture(t *testing.T) *threadSyncFixture {
	t.Helper()
	f := &threadSyncFixture{threadToolFixture: newThreadToolFixture(t), credentials: &threadSyncCredentials{}, bodies: make(chan map[string]string, 20)}
	f.repo.project.Repositories = []api.RepositoryBinding{
		{ConnectorID: "gitlab", RepositoryURL: "https://git.example.test/acme/repo.git", Directory: "repo-0123456789abcdef/repo"},
		{ConnectorID: "github", RepositoryURL: "https://git.example.test/acme/other.git", Directory: "repo-fedcba9876543210/other"},
	}
	for _, binding := range f.repo.project.Repositories {
		f.actual.Repositories = append(f.actual.Repositories, conversationworkspace.Repository{Path: binding.Directory, Head: strings.Repeat("a", 40), Branch: "stale-feature"})
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/internal/v1/session-workspaces/repositories":
			if r.Method != http.MethodGet || r.URL.Query().Get("projectId") != f.repo.project.ID || r.URL.Query().Get("workspaceId") != f.turn.WorkspaceID {
				t.Error("readiness checked wrong scope")
			}
			_ = json.NewEncoder(w).Encode(f.actual)
		case "/internal/v1/session-workspaces/repository-sync":
			var body map[string]string
			if json.NewDecoder(r.Body).Decode(&body) != nil {
				t.Error("invalid sync body")
			}
			f.bodies <- body
			if f.failure != "" {
				w.WriteHeader(http.StatusBadGateway)
				_ = json.NewEncoder(w).Encode(map[string]string{"code": f.failure})
				return
			}
			branch := body["branch"]
			if branch == "" {
				branch = "main"
			}
			_ = json.NewEncoder(w).Encode(conversationworkspace.RepositorySyncResult{Path: "repositories/" + body["directory"], Branch: branch, Head: strings.Repeat("b", 40)})
		default:
			t.Errorf("unexpected workspace endpoint %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	service, err := conversationworkspace.New(conversationworkspace.Config{ResolveRuntime: func(context.Context, iam.Principal) (conversationworkspace.RuntimeAccess, error) {
		return conversationworkspace.RuntimeAccess{RuntimeEndpoint: conversationworkspace.RuntimeEndpoint{BaseURL: server.URL, Generation: 7}}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	_ = f.app.SetConversationWorkspace(service)
	(*f.app.RepositoryCloneJobsPtrForTest()) = &memoryCloneJobs{}
	(*f.app.RepositoryCredentialsPtrForTest()) = f.credentials
	return f
}

func (f *threadSyncFixture) create(t *testing.T, selected []string) error {
	t.Helper()
	input := api.ThreadCreate{Title: "工作", Objective: "核对", ParentConversationID: f.turn.ConversationID, Repositories: selected}
	value, _ := json.Marshal(input)
	_, err := f.app.ProjectOperation(t.Context(), f.principal, api.Request{
		Operation: "project.thread.create", WorkspaceID: f.turn.WorkspaceID, ProjectID: f.repo.project.ID,
		ConversationID: "new-thread", IdempotencyKey: "create-intent", Value: value,
	})
	return err
}

func (f *threadSyncFixture) assertNoCreate(t *testing.T) {
	t.Helper()
	for _, request := range f.repo.requests {
		if request.Operation == "project.thread.create" {
			t.Fatal("failed sync reached Thread creation")
		}
	}
}

func TestThreadCreationSyncsOnlySelectedBoundRepositoryOverHTTP(t *testing.T) {
	f := newThreadSyncFixture(t)
	binding := f.repo.project.Repositories[1]
	f.repo.project.Instructions = "主分支: release/next"
	(*
	// 未选择仓库仍在克隆，不应阻止本次选择或触发同步。
	f.app.RepositoryCloneJobsPtrForTest()) = &memoryCloneJobs{jobs: []workspaceagent.RepositoryCloneRecord{{
		WorkspaceID: f.turn.WorkspaceID, ProjectID: f.repo.project.ID, UserID: f.principal.SubjectID,
		URL:                f.repo.project.Repositories[0].RepositoryURL,
		RepositoryCloneJob: workspaceagent.RepositoryCloneJob{Path: "repositories/" + f.repo.project.Repositories[0].Directory, State: workspaceagent.RepositoryCloneRunning},
	}}}
	if err := f.create(t, []string{binding.Directory}); err != nil {
		t.Fatal(err)
	}
	if len(f.bodies) != 1 || len(f.credentials.calls) != 1 {
		t.Fatalf("syncs=%d credential resolutions=%v", len(f.bodies), f.credentials.calls)
	}
	body := <-f.bodies
	if body["url"] != binding.RepositoryURL || body["directory"] != binding.Directory || body["branch"] != "release/next" || body["token"] != "personal-github" || body["projectId"] != f.repo.project.ID || body["conversationId"] != "" {
		t.Fatalf("selected binding lost remote, directory, branch, scope or credential")
	}
	if f.credentials.calls[0] != f.principal.SubjectID+":"+binding.RepositoryURL+":"+binding.ConnectorID {
		t.Fatalf("credential resolution did not use current owner and binding: %v", f.credentials.calls)
	}
	if f.repo.requests[len(f.repo.requests)-1].Operation != "project.thread.create" {
		t.Fatal("successful sync did not reach create")
	}
}

func TestThreadCreationRepositorySelectionAndBaseBranchDefaults(t *testing.T) {
	for _, tc := range []struct {
		name     string
		selected []string
		detached bool
		want     int
	}{
		{name: "inherit", want: 2},
		{name: "explicit-empty", selected: []string{}, want: 0},
		{name: "inherit-skips-detached", detached: true, want: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newThreadSyncFixture(t)
			if tc.detached {
				f.repo.project.DetachedRepositories = []string{f.repo.project.Repositories[0].Directory}
			}
			if err := f.create(t, tc.selected); err != nil {
				t.Fatal(err)
			}
			if len(f.bodies) != tc.want {
				t.Fatalf("syncs=%d want=%d", len(f.bodies), tc.want)
			}
			for range tc.want {
				if body := <-f.bodies; body["branch"] != "" {
					t.Fatal("inferred base from stale checkout branch")
				}
			}
		})
	}
}

func TestThreadCreationRejectsAuthenticationAndSyncFailures(t *testing.T) {
	for _, tc := range []struct {
		name    string
		resolve error
		failure string
		want    error
		calls   int
	}{
		{name: "credential-revoked", resolve: conversationworkspace.ErrCloneAuthentication, want: conversationworkspace.ErrCloneAuthentication},
		{name: "remote-authentication", failure: "authentication", want: conversationworkspace.ErrCloneAuthentication, calls: 1},
		{name: "network", failure: "network", want: conversationworkspace.ErrCloneNetwork, calls: 1},
		{name: "timeout", failure: "timeout", want: conversationworkspace.ErrCloneTimeout, calls: 1},
		{name: "git-failed", failure: "failed", want: conversationworkspace.ErrCloneFailed, calls: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newThreadSyncFixture(t)
			f.credentials.err, f.failure = tc.resolve, tc.failure
			if err := f.create(t, nil); !errors.Is(err, tc.want) {
				t.Fatalf("failure hidden: %v want=%v", err, tc.want)
			}
			f.assertNoCreate(t)
			if len(f.bodies) != tc.calls {
				t.Fatalf("unexpected sync calls: %d", len(f.bodies))
			}
		})
	}
}

func TestThreadCreationChecksReadinessBeforeCredentialOrSync(t *testing.T) {
	for _, state := range []string{workspaceagent.RepositoryCloneQueued, workspaceagent.RepositoryCloneRunning, workspaceagent.RepositoryCloneFailed, workspaceagent.RepositoryCloneInterrupted} {
		t.Run(state, func(t *testing.T) {
			f := newThreadSyncFixture(t)
			binding := f.repo.project.Repositories[0]
			(*f.app.RepositoryCloneJobsPtrForTest()) = &memoryCloneJobs{jobs: []workspaceagent.RepositoryCloneRecord{{
				WorkspaceID: f.turn.WorkspaceID, ProjectID: f.repo.project.ID, UserID: f.principal.SubjectID, URL: binding.RepositoryURL,
				RepositoryCloneJob: workspaceagent.RepositoryCloneJob{Path: "repositories/" + binding.Directory, State: state},
			}}}
			if err := f.create(t, []string{binding.Directory}); !errors.Is(err, workspaceagent.ErrConversationNotReady) {
				t.Fatalf("unready repository accepted: %v", err)
			}
			f.assertNoCreate(t)
			if len(f.credentials.calls) != 0 || len(f.bodies) != 0 {
				t.Fatal("unready checkout reached credential or sync boundary")
			}
		})
	}
}

func TestThreadCreationLegacyRepositoriesRequireBindings(t *testing.T) {
	f := newThreadSyncFixture(t)
	f.repo.project.Repositories = nil
	if err := f.create(t, []string{f.actual.Repositories[0].Path}); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
		t.Fatalf("unbound legacy repository silently used old HEAD: %v", err)
	}
	f.assertNoCreate(t)
	if err := f.create(t, nil); err != nil {
		t.Fatalf("legacy Thread without repository rejected: %v", err)
	}
	if len(f.bodies) != 0 || len(f.credentials.calls) != 0 {
		t.Fatal("legacy project guessed remote credentials")
	}
}

func TestThreadCreationReplayDoesNotResyncPreparedRepository(t *testing.T) {
	f := newThreadSyncFixture(t)
	raw, _ := json.Marshal(f.repo.thread)
	f.repo.response["project.thread.lookup"] = raw
	f.repo.response["project.thread.resume"] = raw
	f.credentials.err = conversationworkspace.ErrCloneAuthentication
	if err := f.create(t, nil); err != nil {
		t.Fatal(err)
	}
	if len(f.bodies) != 0 || len(f.credentials.calls) != 0 || len(f.repo.requests) != 2 || f.repo.requests[1].Operation != "project.thread.resume" {
		t.Fatal("prepared retry refreshed or revalidated mutable repositories")
	}
}

func TestThreadCreationRejectsInvalidScopeBeforeSync(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*threadSyncFixture)
		want   error
	}{
		{name: "archived", mutate: func(f *threadSyncFixture) { f.repo.project.Archived = true }, want: workspaceagent.ErrConflict},
		{name: "detached", mutate: func(f *threadSyncFixture) {
			f.repo.project.DetachedRepositories = []string{f.repo.project.Repositories[0].Directory}
		}, want: workspaceagent.ErrInvalid},
		{name: "missing-checkout", mutate: func(f *threadSyncFixture) { f.actual.Repositories = nil }, want: workspaceagent.ErrConversationNotReady},
		{name: "invalid-base-branch", mutate: func(f *threadSyncFixture) { f.repo.project.Instructions = "主分支: ../main" }, want: workspaceagent.ErrInvalid},
		{name: "missing-credential-resolver", mutate: func(f *threadSyncFixture) { (*f.app.RepositoryCredentialsPtrForTest()) = nil }, want: conversationworkspace.ErrCloneAuthentication},
		{name: "missing-connector", mutate: func(f *threadSyncFixture) { f.repo.project.Repositories[0].ConnectorID = "" }, want: conversationworkspace.ErrCloneAuthentication},
		{name: "missing-clone-store", mutate: func(f *threadSyncFixture) { (*f.app.RepositoryCloneJobsPtrForTest()) = nil }, want: workspaceagent.ErrCapabilityUnavailable},
		{name: "unknown-parent", mutate: func(f *threadSyncFixture) { f.turn.ConversationID = "missing-parent" }, want: workspaceagent.ErrNotFound},
		{name: "foreign-workspace", mutate: func(f *threadSyncFixture) { f.principal.WorkspaceIDs = nil }, want: workspaceagent.ErrForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newThreadSyncFixture(t)
			tc.mutate(f)
			if err := f.create(t, []string{f.repo.project.Repositories[0].Directory}); !errors.Is(err, tc.want) {
				t.Fatalf("invalid scope accepted: %v want=%v", err, tc.want)
			}
			f.assertNoCreate(t)
			if len(f.bodies) != 0 || len(f.credentials.calls) != 0 {
				t.Fatal("invalid scope reached credential or sync boundary")
			}
		})
	}
}
