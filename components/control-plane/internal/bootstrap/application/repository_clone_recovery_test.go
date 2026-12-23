package application

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	chat "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	workspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	development "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type cloneRecoveryFixture struct {
	principal iam.Principal
	calls     int
	failure   error
}

func (f *cloneRecoveryFixture) ResolveActivePrincipal(context.Context, string) (iam.Principal, error) {
	return f.principal, f.failure
}
func (f *cloneRecoveryFixture) ReconcileRepositoryClones(context.Context, iam.Principal) error {
	f.calls++
	return f.failure
}

func TestCloneRecoverySkipsInactiveOwnersAndBacksOffFailures(t *testing.T) {
	t.Parallel()
	now := time.Now()
	retries := map[string]cloneRecoveryRetry{}
	owners := learningOwnersFake{records: []development.PersonalEnvironment{{UserID: "running", DesiredState: development.DesiredRunning}, {UserID: "deleted", DesiredState: development.DesiredRunning, DeletedAt: &now}, {UserID: "stopped"}}}
	fixture := &cloneRecoveryFixture{principal: iam.Principal{SubjectID: "running", Status: iam.UserActive, WorkspaceIDs: []string{"workspace"}}}
	if err := reconcileRepositoryCloneOwners(t.Context(), owners, fixture, fixture, retries); err != nil || fixture.calls != 1 {
		t.Fatalf("scan: calls=%d err=%v", fixture.calls, err)
	}
	fixture.failure = errors.New("dependency unavailable")
	if err := reconcileRepositoryCloneOwners(t.Context(), owners, fixture, fixture, retries); err != nil || retries["running"].delay != 5*time.Second {
		t.Fatalf("failure: %+v %v", retries, err)
	}
	fixture.failure = nil
	if err := reconcileRepositoryCloneOwners(t.Context(), owners, fixture, fixture, retries); err != nil || fixture.calls != 1 {
		t.Fatalf("backoff ignored: %d %v", fixture.calls, err)
	}
	for range 20 {
		delay := nextCloneRecoveryDelay(retries["running"].delay)
		retries["running"] = cloneRecoveryRetry{delay: delay}
	}
	if retries["running"].delay != time.Minute {
		t.Fatalf("unbounded delay: %+v", retries)
	}
	owners.err = errors.New("directory unavailable")
	if err := reconcileRepositoryCloneOwners(t.Context(), owners, fixture, fixture, retries); err == nil {
		t.Fatal("directory failure hidden")
	}
}

type recoveredCloneWorkspace struct {
	chat.ConversationWorkspaceService
	started chan string
}

func (w recoveredCloneWorkspace) Prepare(context.Context, iam.Principal, string, string) (workspace.Binding, error) {
	return workspace.Binding{EnvironmentGeneration: 7}, nil
}
func (w recoveredCloneWorkspace) CloneRepository(_ context.Context, _ iam.Principal, q workspace.RepositoryCloneRequest, _ workspace.RepositoryCloneCredential) (workspace.RepositoryCloneResult, error) {
	w.started <- q.Directory
	return workspace.RepositoryCloneResult{Path: "repositories/" + q.Directory}, nil
}

// 重建控制面 dispatcher，保留同一真实 Runner SQLite；无需浏览器调用就继续第三个 queued 项。
func TestCloneRecoveryAfterControlPlaneRestartUsesRunnerQueueWithoutBrowser(t *testing.T) {
	f, client := cloneRecoveryRunner(t)
	conversation := api.Conversation{ID: "recovery-session", UserID: f.owner.SubjectID, WorkspaceID: "workspace", Type: "agent_session", RuntimeID: "codex", Title: "new", ActionMode: "automatic", ActionModeRevision: 1, AgentBotID: "assistant", AgentBotRevision: 1, EnvironmentGeneration: 7, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
	call := func(q api.Request) json.RawMessage {
		t.Helper()
		out, err := client.CallAgentConversation(t.Context(), f.owner.SubjectID, q)
		if err != nil || out.Error != "" {
			t.Fatalf("%s: %v %s", q.Operation, err, out.Error)
		}
		return out.Data
	}
	body, _ := json.Marshal(conversation)
	call(api.Request{Operation: "prepare", WorkspaceID: "workspace", Value: body})
	// 已转交的本地队列在控制面重启后仍从 Runner 的持久标记恢复。
	call(api.Request{Operation: "clone.legacy.begin", WorkspaceID: "workspace"})
	call(api.Request{Operation: "clone.legacy.finish", WorkspaceID: "workspace"})
	for _, id := range []string{"first", "second", "third"} {
		body, _ = json.Marshal(map[string]any{"id": id, "UserID": f.owner.SubjectID, "WorkspaceID": "workspace", "ConversationID": conversation.ID, "RequestID": id, "RequestSHA256": id, "DestinationKey": id, "URL": "https://git.example/team/repo.git", "Directory": id, "path": "repositories/" + id, "createdAt": time.Now().UTC()})
		call(api.Request{Operation: "clone.create", WorkspaceID: "workspace", ConversationID: conversation.ID, Value: body, Limit: 20})
	}
	call(api.Request{Operation: "clone.complete", WorkspaceID: "workspace", ConversationID: conversation.ID, TurnID: "first", Status: "succeeded", Text: "repositories/first"})
	local, started := restartedCloneDispatcher(t, client, f.owner, conversation)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		runRepositoryCloneRecovery(ctx, learningOwnersFake{records: []development.PersonalEnvironment{{UserID: f.owner.SubjectID, DesiredState: development.DesiredRunning}}}, &cloneRecoveryFixture{principal: f.owner}, local)
	}()
	select {
	case id := <-started:
		if id != "third" {
			t.Fatalf("unknown running replayed: %s", id)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("queued clone did not resume without browser")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		var jobs []chat.RepositoryCloneJob
		if err := json.Unmarshal(call(api.Request{Operation: "clone.list", WorkspaceID: "workspace", ConversationID: conversation.ID}), &jobs); err != nil {
			t.Fatal(err)
		}
		complete := false
		for _, job := range jobs {
			if job.ID == "third" && job.State == chat.RepositoryCloneSucceeded {
				complete = true
			}
			if job.ID == "second" && job.State != chat.RepositoryCloneRunning {
				t.Fatalf("unknown running mutated: %+v", job)
			}
		}
		if complete {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("completion not persisted in runner")
		}
		poll := time.NewTimer(10 * time.Millisecond)
		<-poll.C
	}
	cancel()
	<-done
}

func cloneRecoveryRunner(t *testing.T) (*projectThreadRunnerFixture, *workspace.AgentConversationClient) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &projectThreadRunnerFixture{t: t, data: filepath.Join(root, "data"), binary: filepath.Join(root, "runner.test"), owner: iam.Principal{SubjectID: dualEndOwner, Status: iam.UserActive, WorkspaceIDs: []string{"workspace"}}}
	if err := os.Mkdir(f.data, 0700); err != nil {
		t.Fatal(err)
	}
	f.build()
	f.start()
	t.Cleanup(func() { f.stop() })
	hub, err := workspace.New(workspace.Config{AgentSessionModels: dualEndModels{}, ResolveRuntime: func(context.Context, iam.Principal) (workspace.RuntimeAccess, error) {
		return workspace.RuntimeAccess{RuntimeEndpoint: workspace.RuntimeEndpoint{BaseURL: "http://" + f.address.Load().(string), Generation: 7}}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	return f, hub.AgentConversations(func(context.Context, string) (iam.Principal, error) { return f.owner, nil })
}

func restartedCloneDispatcher(t *testing.T, client *workspace.AgentConversationClient, principal iam.Principal, conversation api.Conversation) (*chat.LocalConversationRepository, <-chan string) {
	t.Helper()
	local, err := chat.NewLocalConversationRepository(chat.LocalConversationRepositoryConfig{Repository: &chat.PostgresRepository{}, Transport: client, Prepare: func(context.Context, chat.AcceptRequest) (native.RunRequest, error) { return native.RunRequest{}, nil }})
	if err != nil {
		t.Fatal(err)
	}
	repository := chattest.NewMemoryRepository()
	body, _ := json.Marshal(conversation)
	var saved chat.Conversation
	if err = json.Unmarshal(body, &saved); err != nil {
		t.Fatal(err)
	}
	if _, err = repository.PrepareConversation(t.Context(), saved); err != nil {
		t.Fatal(err)
	}
	turns, err := chat.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	contexts, err := chat.NewContextAssembler(dualEndPersonalMemory{})
	if err != nil {
		t.Fatal(err)
	}
	app, err := chat.NewApplication(turns, contexts, dualEndApplicationModels{})
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan string, 3)
	if err = app.SetConversationWorkspace(recoveredCloneWorkspace{started: started}); err != nil {
		t.Fatal(err)
	}
	local.SetCloneDispatcher(app, &cloneRecoveryFixture{principal: principal})
	return local, started
}
