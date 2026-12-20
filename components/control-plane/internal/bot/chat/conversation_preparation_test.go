package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type preparationWorkspace struct {
	workspaceagent.ConversationWorkspaceService
	list                               conversationworkspace.RepositoryList
	err                                error
	prepareErr                         error
	preparePath                        string
	prepareGeneration                  uint64
	malformedPath, malformedGeneration bool
}

// 既有 Thread 测试共用的 fake 需要显式实现项目目录准备读链路。
func (workspace *fakeConversationWorkspace) PrepareProject(ctx context.Context, principal iam.Principal, ws, conv, _ string) (conversationworkspace.Binding, error) {
	return workspace.Prepare(ctx, principal, ws, conv)
}

func (w *preparationWorkspace) Prepare(_ context.Context, _ iam.Principal, ws, conv string) (conversationworkspace.Binding, error) {
	if w.prepareErr != nil {
		return conversationworkspace.Binding{}, w.prepareErr
	}
	path := w.preparePath
	if path == "" {
		path = "/workspace/sessions/" + ws + "/" + conv
	}
	generation := w.prepareGeneration
	if generation == 0 {
		generation = 1
	}
	if w.malformedPath {
		path = ""
	}
	if w.malformedGeneration {
		generation = 0
	}
	return conversationworkspace.Binding{WorkspaceID: ws, ConversationID: conv, Path: path, EnvironmentGeneration: generation}, nil
}
func (w *preparationWorkspace) PrepareProject(ctx context.Context, principal iam.Principal, ws, conv, _ string) (conversationworkspace.Binding, error) {
	return w.Prepare(ctx, principal, ws, conv)
}
func (w *preparationWorkspace) ListRepositories(context.Context, iam.Principal, string, string) (conversationworkspace.RepositoryList, error) {
	return w.list, w.err
}
func (w *preparationWorkspace) ListProjectRepositories(context.Context, iam.Principal, string, string) (conversationworkspace.RepositoryList, error) {
	return w.list, w.err
}

type preparationCloneQueue struct {
	workspaceagent.RepositoryCloneJobRepository
	jobs []workspaceagent.RepositoryCloneRecord
	err  error
}

func (q *preparationCloneQueue) ListRepositoryClones(_ context.Context, user, ws, conv string) ([]workspaceagent.RepositoryCloneRecord, error) {
	if q.err != nil {
		return nil, q.err
	}
	var jobs []workspaceagent.RepositoryCloneRecord
	for _, job := range q.jobs {
		if job.UserID == user && job.WorkspaceID == ws && job.ConversationID == conv {
			jobs = append(jobs, job)
		}
	}
	return jobs, nil
}
func (q *preparationCloneQueue) ListProjectRepositoryClones(_ context.Context, user, ws, project, machine string) ([]workspaceagent.RepositoryCloneRecord, error) {
	if q.err != nil {
		return nil, q.err
	}
	var jobs []workspaceagent.RepositoryCloneRecord
	for _, job := range q.jobs {
		if job.UserID == user && job.WorkspaceID == ws && job.ProjectID == project && job.MachineID == machine {
			jobs = append(jobs, job)
		}
	}
	return jobs, nil
}

func preparationFixture(t *testing.T, project bool) (*workspaceagent.Application, *preparationWorkspace, *preparationCloneQueue, iam.Principal) {
	t.Helper()
	principal := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	repo := &projectAssociationAuthority{MemoryRepository: chattest.NewMemoryRepository(), project: api.Project{ID: "project-a", WorkspaceID: "workspace-a", UserID: "user-a", Repositories: []api.RepositoryBinding{{Directory: "repo-a", RepositoryURL: "https://example.test/repo.git"}}}}
	conversation := workspaceagent.Conversation{ID: "conversation-a", UserID: "user-a", WorkspaceID: "workspace-a", Type: workspaceagent.ConversationTypeAgentSession, RuntimeID: workspaceagent.DefaultMainAgentRuntime, ActionMode: workspaceagent.ActionModeSmartApproval, ActionModeRevision: 1, AgentBotID: workspaceagent.FusionBotAgentID, AgentBotRevision: 1, EnvironmentGeneration: 1}
	if project {
		repo.project.Kind = "repository"
		conversation.ProjectID = "project-a"
	} else {
		conversation.Repositories = repo.project.Repositories
	}
	if _, err := repo.PrepareConversation(t.Context(), conversation); err != nil {
		t.Fatal(err)
	}
	workspace := &preparationWorkspace{list: conversationworkspace.RepositoryList{Repositories: []conversationworkspace.Repository{{Path: "repo-a", Head: "abc"}}}}
	queue := &preparationCloneQueue{}
	app := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: workspaceagent.NewServiceForTest(workspaceagent.TestService{Repository: repo, Now: time.Now}), Workspace: workspace, RepositoryCloneJobs: queue})
	app.ValidateRuntimeTarget = func(context.Context, iam.Principal, string, string, string) error { return nil }
	return app, workspace, queue, principal
}

func TestConversationPreparationRequiresActualCheckoutAndLatestClone(t *testing.T) {
	for _, project := range []bool{false, true} {
		t.Run(map[bool]string{false: "conversation", true: "project"}[project], func(t *testing.T) {
			app, workspace, queue, principal := preparationFixture(t, project)
			job := workspaceagent.RepositoryCloneRecord{RepositoryCloneJob: workspaceagent.RepositoryCloneJob{ID: "one", Path: "repositories/repo-a", State: workspaceagent.RepositoryCloneRunning, CreatedAt: time.Now()}, UserID: "user-a", WorkspaceID: "workspace-a", ConversationID: "conversation-a", DestinationKey: "repo-a", URL: "https://example.test/repo.git"}
			if project {
				job.ConversationID = ""
				job.ProjectID = "project-a"
			}
			queue.jobs = []workspaceagent.RepositoryCloneRecord{job}
			workspace.list.CloneProgress = []conversationworkspace.RepositoryCloneProgress{{ID: "old", Path: "repositories/repo-a", Stage: "receiving"}}
			assert := func(want string) {
				t.Helper()
				got, err := app.GetConversationPreparation(t.Context(), principal, "workspace-a", "conversation-a")
				if err != nil || got.State != want {
					t.Fatalf("state=%+v err=%v want=%s", got, err, want)
				}
			}
			assert("preparing") // HEAD exists, but the latest clone still runs.
			queue.jobs = nil
			assert("ready") // An existing associated checkout needs no historical job.
			workspace.list.Repositories = nil
			assert("failed") // Missing checkout without a job must terminate.
			workspace.list.Repositories = []conversationworkspace.Repository{{Path: "repo-a", Head: "abc"}}
			queue.jobs = []workspaceagent.RepositoryCloneRecord{job}
			status, _ := app.GetConversationPreparation(t.Context(), principal, "workspace-a", "conversation-a")
			if status.Resources[2].Progress != nil {
				t.Fatal("old attempt progress joined the current clone")
			}
			workspace.list.CloneProgress[0].ID = "one"
			queue.jobs[0].State = workspaceagent.RepositoryCloneFailed
			assert("failed")
			status, _ = app.GetConversationPreparation(t.Context(), principal, "workspace-a", "conversation-a")
			if status.Resources[2].Progress != nil {
				t.Fatal("terminal clone retained live progress")
			}
			queue.jobs = append(queue.jobs, job)
			queue.jobs[1].ID, queue.jobs[1].State, queue.jobs[1].CreatedAt = "two", workspaceagent.RepositoryCloneSucceeded, time.Now().Add(time.Second)
			assert("ready")
			queue.jobs[1].URL = "https://example.test/other.git"
			assert("failed")
			queue.jobs[1].URL = job.URL
			workspace.list.Repositories[0].Head = ""
			assert("failed")
			queue.err = errors.New("queue unavailable")
			if _, err := app.GetConversationPreparation(t.Context(), principal, "workspace-a", "conversation-a"); err == nil {
				t.Fatal("queue failure must not read as an empty list")
			}
		})
	}
}

func TestConversationPreparationQuickSessionAndOwnership(t *testing.T) {
	app, workspace, _, principal := preparationFixture(t, false)
	if _, err := app.TurnsForTest().PrepareConversation(t.Context(), workspaceagent.Conversation{ID: "quick", UserID: "user-a", WorkspaceID: "workspace-a", Type: workspaceagent.ConversationTypeAgentSession, RuntimeID: workspaceagent.DefaultMainAgentRuntime, ActionMode: workspaceagent.ActionModeSmartApproval, ActionModeRevision: 1, AgentBotID: workspaceagent.FusionBotAgentID, AgentBotRevision: 1, EnvironmentGeneration: 1}); err != nil {
		t.Fatal(err)
	}
	status, err := app.GetConversationPreparation(t.Context(), principal, "workspace-a", "quick")
	if err != nil || status.State != "ready" || len(status.Resources) != 2 {
		t.Fatalf("quick status=%+v error=%v", status, err)
	}
	workspace.prepareErr = errors.New("directory unavailable")
	if _, err := app.GetConversationPreparation(t.Context(), principal, "workspace-a", "quick"); err == nil {
		t.Fatal("workspace prepare failure was hidden")
	}
	if _, err = app.GetConversationPreparation(t.Context(), iam.Principal{SubjectID: "user-b", WorkspaceIDs: []string{"workspace-a"}}, "workspace-a", "conversation-a"); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("foreign owner error=%v", err)
	}
	if _, err = app.GetConversationPreparation(t.Context(), principal, "workspace-b", "conversation-a"); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("foreign workspace error=%v", err)
	}
}

func TestConversationPreparationThreadUsesSelectedRepositories(t *testing.T) {
	app, workspace, queue, principal := preparationFixture(t, true)
	authority := app.TurnsForTest().RepositoryForTest().(*projectAssociationAuthority)
	authority.project.Kind = "project"
	authority.response = map[string]json.RawMessage{}
	authority.project.Repositories = append(authority.project.Repositories, api.RepositoryBinding{Directory: "repo-b", RepositoryURL: "https://example.test/b.git"})
	child := workspaceagent.Conversation{ID: "thread-a", UserID: "user-a", WorkspaceID: "workspace-a", ProjectID: "project-a", ThreadID: "thread-a", Type: workspaceagent.ConversationTypeAgentSession, RuntimeID: workspaceagent.DefaultMainAgentRuntime, ActionMode: workspaceagent.ActionModeSmartApproval, ActionModeRevision: 1, AgentBotID: workspaceagent.FusionBotAgentID, AgentBotRevision: 1, EnvironmentGeneration: 1}
	if _, err := app.TurnsForTest().PrepareConversation(t.Context(), child); err != nil {
		t.Fatal(err)
	}
	thread := api.Thread{ID: "thread-a", WorkspaceID: "workspace-a", ProjectID: "project-a", Context: api.ProjectContext{Project: authority.project}, Repositories: []api.ThreadRepository{{Path: "repo-a", Name: "repo-a"}}}
	authority.response["project.thread.get"], _ = json.Marshal(thread)
	workspace.list.Repositories = []conversationworkspace.Repository{{Path: "repo-a", Head: "abc"}}
	status, err := app.GetConversationPreparation(t.Context(), principal, "workspace-a", "thread-a")
	if err != nil || status.State != "ready" || len(status.Resources) != 3 {
		t.Fatalf("selected status=%+v err=%v", status, err)
	}
	thread.Repositories = []api.ThreadRepository{}
	authority.response["project.thread.get"], _ = json.Marshal(thread)
	queue.err = errors.New("queue should not be read for empty thread selection")
	status, err = app.GetConversationPreparation(t.Context(), principal, "workspace-a", "thread-a")
	if err != nil || status.State != "ready" || len(status.Resources) != 2 {
		t.Fatalf("empty selected status=%+v err=%v", status, err)
	}
}

func TestThreadPreparationRecognizesNestedAndLegacyWorktrees(t *testing.T) {
	for _, test := range []struct{ worktree, checkout string }{
		{"/workspace/thread/repositories/owner/MyRepo", "owner/MyRepo"},
		{"/workspace/thread/repositories/MyRepo", "MyRepo"},
	} {
		repo := api.ThreadRepository{Path: "owner/MyRepo", Name: "MyRepo", WorktreePath: test.worktree}
		actual := conversationworkspace.RepositoryList{Repositories: []conversationworkspace.Repository{{Path: test.checkout, Head: "abc"}}}
		resource, err := workspaceagent.ThreadPreparationResource(repo, nil, actual)
		if err != nil || resource.State != "ready" || resource.Path != "repositories/"+test.checkout {
			t.Fatalf("worktree %q: %+v %v", test.worktree, resource, err)
		}
	}
}

func TestThreadPreparationIgnoresLaterProjectCloneAndDetach(t *testing.T) {
	app, workspace, queue, principal := preparationFixture(t, true)
	authority := app.TurnsForTest().RepositoryForTest().(*projectAssociationAuthority)
	authority.project.Kind = "project"
	authority.response = map[string]json.RawMessage{}
	child := workspaceagent.Conversation{ID: "thread-a", UserID: principal.SubjectID, WorkspaceID: "workspace-a", ProjectID: "project-a", ThreadID: "thread-a", Type: workspaceagent.ConversationTypeAgentSession, RuntimeID: workspaceagent.DefaultMainAgentRuntime, ActionMode: workspaceagent.ActionModeSmartApproval, ActionModeRevision: 1, AgentBotID: workspaceagent.FusionBotAgentID, AgentBotRevision: 1, EnvironmentGeneration: 1}
	if _, err := app.TurnsForTest().PrepareConversation(t.Context(), child); err != nil {
		t.Fatal(err)
	}
	thread := api.Thread{ID: child.ID, WorkspaceID: child.WorkspaceID, ProjectID: child.ProjectID, Context: api.ProjectContext{Project: authority.project}, Repositories: []api.ThreadRepository{{Path: "repo-a", Name: "repo-a", Head: "frozen"}}}
	authority.response["project.thread.get"], _ = json.Marshal(thread)
	// Project 的后来状态不属于已冻结 Thread 的仓库准备依据。
	workspace.list.Repositories = []conversationworkspace.Repository{{Path: "repo-a", Head: "thread-head"}}
	for _, state := range []string{workspaceagent.RepositoryCloneQueued, workspaceagent.RepositoryCloneRunning, workspaceagent.RepositoryCloneFailed} {
		queue.jobs = []workspaceagent.RepositoryCloneRecord{{RepositoryCloneJob: workspaceagent.RepositoryCloneJob{ID: "later", Path: "repositories/repo-a", State: state, CreatedAt: time.Now()}, UserID: principal.SubjectID, WorkspaceID: child.WorkspaceID, ProjectID: child.ProjectID, DestinationKey: "repo-a", URL: "https://example.test/repo.git"}}
		status, err := app.GetConversationPreparation(t.Context(), principal, child.WorkspaceID, child.ID)
		if err != nil || status.State != "ready" || len(status.Resources) != 3 || status.Resources[2].State != "ready" || status.Resources[2].Job != nil {
			t.Fatalf("later project clone %s affected Thread status=%+v err=%v", state, status, err)
		}
	}
	authority.project.DetachedRepositories = []string{"repo-a"}
	(*app.RepositoryCloneJobsPtrForTest()) = nil
	status, err := app.GetConversationPreparation(t.Context(), principal, child.WorkspaceID, child.ID)
	if err != nil || status.State != "ready" {
		t.Fatalf("Thread required project clone queue: %+v %v", status, err)
	}
	contexts, err := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}})
	if err != nil {
		t.Fatal(err)
	}
	(*app.ContextsPtrForTest()) = contexts
	(*app.ModelsPtrForTest()) = workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}}
	request := workspaceagent.SubmitTurnRequest{WorkspaceID: child.WorkspaceID, ConversationID: child.ID, ConversationType: workspaceagent.ConversationTypeAgentSession, AgentBotID: workspaceagent.FusionBotAgentID, Text: "continue", IdempotencyKey: "thread-continues"}
	if accepted, err := app.SubmitTurn(t.Context(), principal, request); err != nil || accepted.Turn.ID == "" {
		t.Fatalf("detached project blocked old Thread: %+v %v", accepted, err)
	}
}

func TestThreadPreparationRejectsMissingCheckoutEvenAfterProjectDetach(t *testing.T) {
	for _, test := range []struct {
		name string
		list conversationworkspace.RepositoryList
		code string
	}{
		{name: "missing checkout", code: "thread_worktree_missing"},
		{name: "empty head", list: conversationworkspace.RepositoryList{Repositories: []conversationworkspace.Repository{{Path: "repo-a"}}}, code: "thread_head_unavailable"},
	} {
		t.Run(test.name, func(t *testing.T) {
			app, workspace, _, principal := preparationFixture(t, true)
			authority := app.TurnsForTest().RepositoryForTest().(*projectAssociationAuthority)
			authority.project.Kind = "project"
			authority.response = map[string]json.RawMessage{}
			child := workspaceagent.Conversation{ID: "thread-a", UserID: principal.SubjectID, WorkspaceID: "workspace-a", ProjectID: "project-a", ThreadID: "thread-a", Type: workspaceagent.ConversationTypeAgentSession, RuntimeID: workspaceagent.DefaultMainAgentRuntime, ActionMode: workspaceagent.ActionModeSmartApproval, ActionModeRevision: 1, AgentBotID: workspaceagent.FusionBotAgentID, AgentBotRevision: 1, EnvironmentGeneration: 1}
			if _, err := app.TurnsForTest().PrepareConversation(t.Context(), child); err != nil {
				t.Fatal(err)
			}
			thread := api.Thread{ID: child.ID, WorkspaceID: child.WorkspaceID, ProjectID: child.ProjectID, Context: api.ProjectContext{Project: authority.project}, Repositories: []api.ThreadRepository{{Path: "repo-a", Name: "repo-a", Head: "frozen"}}}
			authority.response["project.thread.get"], _ = json.Marshal(thread)
			authority.project.DetachedRepositories = []string{"repo-a"}
			workspace.list = test.list
			(*app.RepositoryCloneJobsPtrForTest()) = nil
			status, err := app.GetConversationPreparation(t.Context(), principal, child.WorkspaceID, child.ID)
			if err != nil || status.State != "failed" || len(status.Resources) != 3 || status.Resources[2].ErrorCode != test.code || status.Resources[2].Job != nil {
				t.Fatalf("missing Thread checkout status=%+v err=%v", status, err)
			}
			request := workspaceagent.SubmitTurnRequest{WorkspaceID: child.WorkspaceID, ConversationID: child.ID, ConversationType: workspaceagent.ConversationTypeAgentSession, Text: "continue", IdempotencyKey: "missing-thread-checkout"}
			if _, err := app.SubmitTurn(t.Context(), principal, request); !errors.Is(err, workspaceagent.ErrConversationNotReady) {
				t.Fatalf("missing Thread checkout accepted: %v", err)
			}
		})
	}
}

func TestSubmitTurnRejectsUnreadyRepositoryBeforeModelAndTurn(t *testing.T) {
	for _, project := range []bool{false, true} {
		t.Run(map[bool]string{false: "conversation", true: "new-project-conversation"}[project], func(t *testing.T) {
			app, workspace, queue, principal := preparationFixture(t, project)
			workspace.list.Repositories = nil
			request := workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", ConversationType: workspaceagent.ConversationTypeAgentSession, Text: "work", IdempotencyKey: "unready"}
			if project {
				request.ConversationID = ""
				request.ProjectID = "project-a"
			}
			if _, err := app.SubmitTurn(t.Context(), principal, request); !errors.Is(err, workspaceagent.ErrConversationNotReady) {
				t.Fatalf("submit error=%v", err)
			}
			if _, err := app.TurnsForTest().FindAcceptance(t.Context(), principal.SubjectID, "workspace-a", "unready", workspaceagent.ConversationTypeAgentSession); !errors.Is(err, workspaceagent.ErrNotFound) {
				t.Fatalf("unexpected accepted turn: %v", err)
			}
			queue.err = errors.New("queue unavailable")
			if _, err := app.SubmitTurn(t.Context(), principal, request); err == nil || errors.Is(err, workspaceagent.ErrConversationNotReady) {
				t.Fatalf("queue error hidden: %v", err)
			}
		})
	}
}

func TestSubmitTurnIdempotentReplaySurvivesRepositoryLoss(t *testing.T) {
	app, workspace, _, principal := preparationFixture(t, false)
	contexts, err := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "personal-snapshot-1", SHA256: snapshotSHA256}})
	if err != nil {
		t.Fatal(err)
	}
	(*app.ContextsPtrForTest()) = contexts
	(*app.ModelsPtrForTest()) = workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}}
	(*app.AgentSessionsPtrForTest()) = workspaceagent.BuiltinAgentSessionResolver{}
	request := workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", ConversationType: workspaceagent.ConversationTypeAgentSession, AgentBotID: workspaceagent.FusionBotAgentID, Text: "work", IdempotencyKey: "accepted"}
	first, err := app.SubmitTurn(t.Context(), principal, request)
	if err != nil {
		t.Fatal(err)
	}
	workspace.list.Repositories = nil
	second, err := app.SubmitTurn(t.Context(), principal, request)
	if err != nil || second.Turn.ID != first.Turn.ID {
		t.Fatalf("replay=%+v err=%v", second, err)
	}
}

type preparationModelProbe struct {
	workerModelResolver
	locks int
}

func (probe *preparationModelProbe) Lock(ctx context.Context) (workspaceagent.ModelLock, error) {
	probe.locks++
	return probe.workerModelResolver.Lock(ctx)
}

func (probe *preparationModelProbe) LockDefaultForRuntime(ctx context.Context, runtime string) (workspaceagent.ModelLock, error) {
	probe.locks++
	return probe.workerModelResolver.LockDefaultForRuntime(ctx, runtime)
}

func TestQuickSessionSubmissionChecksEnvironmentAndDirectoryBeforeModel(t *testing.T) {
	for _, tc := range []struct {
		name      string
		configure func(*workspaceagent.Application, *preparationWorkspace)
		want      error
	}{
		{name: "healthy"},
		{name: "workspace unavailable", configure: func(_ *workspaceagent.Application, w *preparationWorkspace) {
			w.prepareErr = conversationworkspace.ErrUnavailable
		}, want: conversationworkspace.ErrUnavailable},
		{name: "missing path", configure: func(_ *workspaceagent.Application, w *preparationWorkspace) { w.malformedPath = true }, want: conversationworkspace.ErrUnavailable},
		{name: "missing generation", configure: func(_ *workspaceagent.Application, w *preparationWorkspace) { w.malformedGeneration = true }, want: conversationworkspace.ErrUnavailable},
		{name: "changed generation", configure: func(_ *workspaceagent.Application, w *preparationWorkspace) { w.prepareGeneration = 2 }, want: workspaceagent.ErrExecutionEnvironment},
		{name: "runtime target failed", configure: func(a *workspaceagent.Application, _ *preparationWorkspace) {
			a.ValidateRuntimeTarget = func(context.Context, iam.Principal, string, string, string) error {
				return workspaceagent.ErrExecutionEnvironment
			}
		}, want: workspaceagent.ErrExecutionEnvironment},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, workspace, _, principal := preparationFixture(t, false)
			if _, err := app.TurnsForTest().PrepareConversation(t.Context(), workspaceagent.Conversation{ID: "quick", UserID: "user-a", WorkspaceID: "workspace-a", Type: workspaceagent.ConversationTypeAgentSession, RuntimeID: workspaceagent.DefaultMainAgentRuntime, ActionMode: workspaceagent.ActionModeSmartApproval, ActionModeRevision: 1, AgentBotID: workspaceagent.FusionBotAgentID, AgentBotRevision: 1, EnvironmentGeneration: 1}); err != nil {
				t.Fatal(err)
			}
			if tc.configure != nil {
				tc.configure(app, workspace)
			}
			contexts, err := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "personal-snapshot-1", SHA256: snapshotSHA256}})
			if err != nil {
				t.Fatal(err)
			}
			(*app.ContextsPtrForTest()), (*app.AgentSessionsPtrForTest()) = contexts, workspaceagent.BuiltinAgentSessionResolver{}
			probe := &preparationModelProbe{workerModelResolver: workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}}}
			(*app.ModelsPtrForTest()) = probe
			request := workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", ConversationID: "quick", ConversationType: workspaceagent.ConversationTypeAgentSession, AgentBotID: workspaceagent.FusionBotAgentID, Text: "work", IdempotencyKey: "quick-send"}
			accepted, err := app.SubmitTurn(t.Context(), principal, request)
			if tc.want == nil {
				if err != nil || accepted.Turn.ID == "" || probe.locks != 1 {
					t.Fatalf("healthy submit=%+v err=%v locks=%d", accepted, err, probe.locks)
				}
				return
			}
			if !errors.Is(err, tc.want) || probe.locks != 0 {
				t.Fatalf("submit err=%v locks=%d want=%v", err, probe.locks, tc.want)
			}
			if _, lookupErr := app.TurnsForTest().FindAcceptance(t.Context(), principal.SubjectID, "workspace-a", request.IdempotencyKey, request.ConversationType); !errors.Is(lookupErr, workspaceagent.ErrNotFound) {
				t.Fatalf("rejected submission created a Turn: %v", lookupErr)
			}
		})
	}
}

func TestNewAgentSessionPreparesDirectoryBeforeModelLock(t *testing.T) {
	app, workspace, _, principal := preparationFixture(t, false)
	workspace.prepareErr = conversationworkspace.ErrUnavailable
	(*app.AgentSessionsPtrForTest()) = workspaceagent.BuiltinAgentSessionResolver{}
	probe := &preparationModelProbe{}
	(*app.ModelsPtrForTest()) = probe
	request := workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", ConversationType: workspaceagent.ConversationTypeAgentSession, Text: "work", IdempotencyKey: "new-quick"}
	if _, err := app.SubmitTurn(t.Context(), principal, request); !errors.Is(err, conversationworkspace.ErrUnavailable) || probe.locks != 0 {
		t.Fatalf("submission error=%v modelLocks=%d", err, probe.locks)
	}
	if _, err := app.TurnsForTest().FindAcceptance(t.Context(), principal.SubjectID, request.WorkspaceID, request.IdempotencyKey, request.ConversationType); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("new session accepted before directory: %v", err)
	}
	workspace.prepareErr = nil
	contexts, err := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "personal-snapshot-1", SHA256: snapshotSHA256}})
	if err != nil {
		t.Fatal(err)
	}
	(*app.ContextsPtrForTest()) = contexts
	probe.workerModelResolver = workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}}
	accepted, err := app.SubmitTurn(t.Context(), principal, request)
	if err != nil || accepted.Turn.ID == "" || accepted.Conversation.AgentBotID != workspaceagent.FusionBotAgentID || accepted.Conversation.AgentBotRevision == 0 || accepted.Conversation.EnvironmentGeneration == 0 || probe.locks != 1 {
		t.Fatalf("prepared default bot submission=%+v err=%v locks=%d", accepted, err, probe.locks)
	}
}

func TestLegacyGenerationStillChecksConfiguredWorkspace(t *testing.T) {
	app, workspace, _, principal := preparationFixture(t, false)
	authority := app.TurnsForTest().RepositoryForTest().(*projectAssociationAuthority)
	authority.Mu.Lock()
	conversation := authority.Conversations["conversation-a"]
	conversation.EnvironmentGeneration = 0
	authority.Conversations["conversation-a"] = conversation
	authority.Mu.Unlock()
	workspace.prepareErr = conversationworkspace.ErrUnavailable
	probe := &preparationModelProbe{}
	(*app.ModelsPtrForTest()) = probe
	request := workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", ConversationType: workspaceagent.ConversationTypeAgentSession, Text: "work", IdempotencyKey: "legacy-unready"}
	if _, err := app.SubmitTurn(t.Context(), principal, request); !errors.Is(err, conversationworkspace.ErrUnavailable) || probe.locks != 0 {
		t.Fatalf("legacy error=%v modelLocks=%d", err, probe.locks)
	}
	if _, err := app.TurnsForTest().FindAcceptance(t.Context(), principal.SubjectID, request.WorkspaceID, request.IdempotencyKey, request.ConversationType); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("legacy Turn was accepted: %v", err)
	}
}

func TestNewAgentSessionRequiresCompleteRuntimePorts(t *testing.T) {
	for _, test := range []struct {
		name     string
		resolver bool
	}{
		{name: "workspace without resolver"},
		{name: "resolver without workspace", resolver: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			service, err := workspaceagent.New(chattest.NewMemoryRepository())
			if err != nil {
				t.Fatal(err)
			}
			contexts, err := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}})
			if err != nil {
				t.Fatal(err)
			}
			probe := &preparationModelProbe{}
			app, err := workspaceagent.NewApplication(service, contexts, probe)
			if err != nil {
				t.Fatal(err)
			}
			if test.resolver {
				_ = app.SetAgentSessionResolver(workspaceagent.BuiltinAgentSessionResolver{})
			} else {
				_ = app.SetConversationWorkspace(&preparationWorkspace{})
			}
			request := workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", ConversationType: workspaceagent.ConversationTypeAgentSession, Text: "work", IdempotencyKey: "partial-runtime"}
			principal := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
			if _, err := app.SubmitTurn(t.Context(), principal, request); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) || probe.locks != 0 {
				t.Fatalf("submission error=%v modelLocks=%d", err, probe.locks)
			}
			if _, err := app.TurnsForTest().FindAcceptance(t.Context(), principal.SubjectID, request.WorkspaceID, request.IdempotencyKey, request.ConversationType); !errors.Is(err, workspaceagent.ErrNotFound) {
				t.Fatalf("partial runtime accepted a Turn: %v", err)
			}
		})
	}
}

func TestConversationPreparationColdWakeHandoffWindow(t *testing.T) {
	app, workspace, _, principal := preparationFixture(t, false)
	store := newMemoryWakeStore()
	coordinator := &wakeStubCoordinator{}
	coordinator.setReady(true)
	(*app.WakeStorePtrForTest()) = store
	(*app.SandboxCoordinatorPtrForTest()) = coordinator

	conv := workspaceagent.Conversation{
		ID:                    "wake-conv-1",
		UserID:                principal.SubjectID,
		WorkspaceID:           "workspace-a",
		Type:                  workspaceagent.ConversationTypeAgentSession,
		RuntimeID:             workspaceagent.DefaultMainAgentRuntime,
		ActionMode:            workspaceagent.ActionModeSmartApproval,
		ActionModeRevision:    1,
		AgentBotID:            workspaceagent.FusionBotAgentID,
		AgentBotRevision:      1,
		EnvironmentGeneration: 1,
	}
	intake := workspaceagent.WakeIntakeRecord{
		ID:                "wake-intake-1",
		UserID:            principal.SubjectID,
		WorkspaceID:       "workspace-a",
		ConversationID:    conv.ID,
		MessageID:         "msg-1",
		TurnID:            "turn-1",
		IdempotencyKey:    "wake-1",
		RequestSHA256:     "sha-1",
		IsNewConversation: true,
		Status:            workspaceagent.WakeIntakePending,
		Acceptance:        workspaceagent.Acceptance{Conversation: conv},
		CreatedAt:         time.Now().UTC(),
		UpdatedAt:         time.Now().UTC(),
	}
	if _, err := store.InsertIntake(t.Context(), intake); err != nil {
		t.Fatal(err)
	}

	assertPreparing := func(wantEnv, wantWs string) {
		t.Helper()
		status, err := app.GetConversationPreparation(t.Context(), principal, "workspace-a", conv.ID)
		if err != nil {
			t.Fatalf("expected preparing status, got err=%v", err)
		}
		if status.State != "preparing" || len(status.Resources) != 2 || status.Resources[0].State != wantEnv || status.Resources[1].State != wantWs {
			t.Fatalf("unexpected preparation status=%+v (want env=%s ws=%s)", status, wantEnv, wantWs)
		}
	}

	// 1. 沙箱已就绪但 Worker 尚未创建 Runner 会话（404）→ preparing (environment=ready, workspace=running)
	assertPreparing("ready", "running")

	// 2. Claimed handing_off 且沙箱仍在唤醒 → preparing (environment=running, workspace=pending)
	coordinator.setWaking()
	if _, found, err := store.ClaimNextPending(t.Context(), time.Now().UTC().Add(time.Second)); err != nil || !found {
		t.Fatalf("claim failed: found=%v err=%v", found, err)
	}
	assertPreparing("running", "pending")

	// 3. 会话虽已写入但工作区目录仍报瞬态不可用 → 仍返回 preparing
	coordinator.setReady(true)
	if _, err := app.TurnsForTest().PrepareConversation(t.Context(), conv); err != nil {
		t.Fatal(err)
	}
	workspace.prepareErr = conversationworkspace.ErrUnavailable
	assertPreparing("ready", "running")
	workspace.prepareErr = nil

	// 4. 非所有者绝不能借冷唤醒暂存读取准备态
	foreign := iam.Principal{SubjectID: "user-b", WorkspaceIDs: []string{"workspace-a"}}
	if _, err := app.GetConversationPreparation(t.Context(), foreign, "workspace-a", conv.ID); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("foreign user error=%v, want ErrNotFound", err)
	}

	// 5. Sandbox stopped / recovery required 即使存在未转交记录也不得伪装为 preparing
	coordinator.setColdStopped()
	workspace.prepareErr = conversationworkspace.ErrUnavailable
	if _, err := app.GetConversationPreparation(t.Context(), principal, "workspace-a", conv.ID); !errors.Is(err, conversationworkspace.ErrUnavailable) {
		t.Fatalf("stopped sandbox error=%v, want ErrUnavailable", err)
	}
	coordinator.mu.Lock()
	coordinator.snap = workspaceagent.PersonalSandboxSnapshot{Exists: true, RecoveryRequired: true}
	coordinator.mu.Unlock()
	if _, err := app.GetConversationPreparation(t.Context(), principal, "workspace-a", conv.ID); !errors.Is(err, workspaceagent.ErrSandboxRecoveryRequired) {
		t.Fatalf("recovery required error=%v, want ErrSandboxRecoveryRequired", err)
	}

	// 6. 恢复就绪并标记 handed_off 后，返回真实权威 ready
	coordinator.setReady(true)
	workspace.prepareErr = nil
	if err := store.MarkHandedOff(t.Context(), intake.ID, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	status, err := app.GetConversationPreparation(t.Context(), principal, "workspace-a", conv.ID)
	if err != nil || status.State != "ready" {
		t.Fatalf("handed off status=%+v err=%v, want ready", status, err)
	}

	// 7. 终态 failed 暂存不得返回 preparing
	failedConvID := "wake-failed-conv"
	failedIntake := intake
	failedIntake.ID = "wake-intake-failed"
	failedIntake.ConversationID = failedConvID
	failedIntake.IdempotencyKey = "wake-failed"
	failedIntake.Status = workspaceagent.WakeIntakeFailed
	failedIntake.Acceptance.Conversation.ID = failedConvID
	if _, err := store.InsertIntake(t.Context(), failedIntake); err != nil {
		t.Fatal(err)
	}
	if _, err := app.GetConversationPreparation(t.Context(), principal, "workspace-a", failedConvID); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("failed wake intake error=%v, want ErrNotFound", err)
	}
}
