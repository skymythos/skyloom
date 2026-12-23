package workspaceagent_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

type memoryCloneJobs struct {
	mu   sync.Mutex
	jobs []workspaceagent.RepositoryCloneRecord
}

func (m *memoryCloneJobs) CreateRepositoryClone(_ context.Context, value workspaceagent.RepositoryCloneRecord, limit int) (workspaceagent.RepositoryCloneRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, job := range m.jobs {
		if job.UserID == value.UserID && job.ConversationID == value.ConversationID && job.RequestID == value.RequestID {
			if job.RequestSHA256 != value.RequestSHA256 {
				return workspaceagent.RepositoryCloneRecord{}, workspaceagent.ErrConflict
			}
			return job, nil
		}
	}
	active := 0
	for _, job := range m.jobs {
		if job.UserID == value.UserID && (job.State == workspaceagent.RepositoryCloneQueued || job.State == workspaceagent.RepositoryCloneRunning) {
			active++
		}
	}
	if active >= limit {
		return workspaceagent.RepositoryCloneRecord{}, workspaceagent.ErrConflict
	}
	m.jobs = append(m.jobs, value)
	return value, nil
}
func (m *memoryCloneJobs) ListRepositoryClones(_ context.Context, userID, workspaceID, conversationID string) ([]workspaceagent.RepositoryCloneRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var result []workspaceagent.RepositoryCloneRecord
	for _, job := range m.jobs {
		if job.UserID == userID && job.WorkspaceID == workspaceID && job.ConversationID == conversationID {
			result = append(result, job)
		}
	}
	return result, nil
}

func (m *memoryCloneJobs) ListProjectRepositoryClones(_ context.Context, userID, workspaceID, projectID, machineID string) ([]workspaceagent.RepositoryCloneRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	result := []workspaceagent.RepositoryCloneRecord{}
	for _, job := range m.jobs {
		if job.UserID == userID && job.WorkspaceID == workspaceID && job.ProjectID == projectID && job.MachineID == machineID {
			result = append(result, job)
		}
	}
	return result, nil
}
func (m *memoryCloneJobs) ClaimRepositoryClone(_ context.Context, owner string, ttl time.Duration, now time.Time) (workspaceagent.RepositoryCloneRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.jobs {
		if m.jobs[i].State != workspaceagent.RepositoryCloneQueued {
			continue
		}
		until := now.Add(ttl)
		m.jobs[i].State, m.jobs[i].LeaseOwner, m.jobs[i].LeaseUntil, m.jobs[i].UpdatedAt = workspaceagent.RepositoryCloneRunning, owner, &until, now
		return m.jobs[i], nil
	}
	return workspaceagent.RepositoryCloneRecord{}, workspaceagent.ErrJobUnavailable
}
func (m *memoryCloneJobs) CompleteRepositoryClone(_ context.Context, id, owner, state, resultPath, code string, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.jobs {
		if m.jobs[i].ID != id || m.jobs[i].LeaseOwner != owner || m.jobs[i].State != workspaceagent.RepositoryCloneRunning {
			continue
		}
		m.jobs[i].State, m.jobs[i].Path, m.jobs[i].ErrorCode, m.jobs[i].UpdatedAt = state, resultPath, code, now
		m.jobs[i].LeaseOwner, m.jobs[i].LeaseUntil = "", nil
		return nil
	}
	return workspaceagent.ErrLeaseLost
}
func (m *memoryCloneJobs) InterruptExpiredRepositoryClones(_ context.Context, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.jobs {
		if m.jobs[i].State == workspaceagent.RepositoryCloneRunning && m.jobs[i].LeaseUntil != nil && !m.jobs[i].LeaseUntil.After(now) {
			m.jobs[i].State, m.jobs[i].ErrorCode = workspaceagent.RepositoryCloneInterrupted, "chat.repository_clone_interrupted"
		}
	}
	return nil
}

type clonePrincipalResolver struct{ principal identity.Principal }

func (r clonePrincipalResolver) ResolveActivePrincipal(context.Context, string) (identity.Principal, error) {
	return r.principal, nil
}

type blockingCloneWorkspace struct {
	progressID string
	called     chan context.Context
	release    chan struct{}
}

func (w *blockingCloneWorkspace) Prepare(context.Context, identity.Principal, string, string) (conversationworkspace.Binding, error) {
	return conversationworkspace.Binding{}, nil
}
func (w *blockingCloneWorkspace) ListFiles(context.Context, identity.Principal, string, string, conversationworkspace.Scope) (conversationworkspace.FileList, error) {
	return conversationworkspace.FileList{}, nil
}
func (w *blockingCloneWorkspace) ReadFile(context.Context, identity.Principal, string, string, conversationworkspace.Scope, string, int64, int) (conversationworkspace.FileChunk, error) {
	return conversationworkspace.FileChunk{}, nil
}
func (w *blockingCloneWorkspace) CloneRepository(ctx context.Context, _ identity.Principal, request conversationworkspace.RepositoryCloneRequest, _ conversationworkspace.RepositoryCloneCredential) (conversationworkspace.RepositoryCloneResult, error) {
	w.progressID = request.ProgressID
	w.called <- ctx
	select {
	case <-w.release:
		return conversationworkspace.RepositoryCloneResult{Path: "repositories/repo"}, nil
	case <-ctx.Done():
		return conversationworkspace.RepositoryCloneResult{}, ctx.Err()
	}
}

func TestRepositoryCloneWorkerIsIndependentFromBrowserCancellation(t *testing.T) {
	turns := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(turns)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemorySnapshotForCloneTest()})
	application, _ := workspaceagent.NewApplication(service, contexts, workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}})
	workspace := &blockingCloneWorkspace{called: make(chan context.Context, 1), release: make(chan struct{})}
	_ = application.SetConversationWorkspace(workspace)
	jobs := &memoryCloneJobs{}
	_ = application.SetRepositoryCloneJobs(jobs)
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "clone", IdempotencyKey: "turn-clone", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock, ConversationType: workspaceagent.ConversationTypeAgentSession, CreateConversation: true})
	if err != nil {
		t.Fatal(err)
	}
	browserCtx, cancelBrowser := context.WithCancel(t.Context())
	job, err := application.StartConversationRepositoryClone(browserCtx, principal, workspaceagent.RepositoryCloneStartRequest{RepositoryCloneRequest: conversationworkspace.RepositoryCloneRequest{WorkspaceID: "workspace-a", ConversationID: accepted.Conversation.ID, URL: "https://git.example.test/acme/repo.git"}, RequestID: "client-request-1"})
	if err != nil || job.State != workspaceagent.RepositoryCloneQueued {
		t.Fatalf("start = %#v, %v", job, err)
	}
	cancelBrowser()
	worker, err := workspaceagent.NewRepositoryCloneWorker(workspaceagent.RepositoryCloneWorkerConfig{Repository: jobs, Application: application, Principals: clonePrincipalResolver{principal}, WorkerID: "worker-a", Timeout: time.Second, LeaseTTL: 2 * time.Second, Concurrency: 1})
	if err != nil {
		t.Fatal(err)
	}
	serviceCtx, cancelService := context.WithCancel(t.Context())
	defer cancelService()
	done := make(chan error, 1)
	go func() { _, processErr := worker.ProcessOne(serviceCtx); done <- processErr }()
	runtimeCtx := <-workspace.called
	if workspace.progressID != job.ID {
		t.Fatalf("progress ID=%q, want job %q", workspace.progressID, job.ID)
	}
	if runtimeCtx.Err() != nil {
		t.Fatalf("browser cancellation reached worker context: %v", runtimeCtx.Err())
	}
	close(workspace.release)
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	listed, _ := application.ListConversationRepositoryClones(t.Context(), principal, "workspace-a", accepted.Conversation.ID)
	if len(listed) != 1 || listed[0].State != workspaceagent.RepositoryCloneSucceeded || listed[0].Path != "repositories/repo" {
		t.Fatalf("jobs = %#v", listed)
	}
}

func personalmemorySnapshotForCloneTest() personalmemory.Snapshot {
	return personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}
}

func TestRepositoryCloneRequestRejectsCredentialsAndIdempotencyMismatch(t *testing.T) {
	if _, err := conversationworkspace.RepositoryCloneDirectory(conversationworkspace.RepositoryCloneRequest{URL: "https://user:token@git.example/repo.git"}); err == nil {
		t.Fatal("URL credentials accepted")
	}
	if _, err := conversationworkspace.RepositoryCloneDirectory(conversationworkspace.RepositoryCloneRequest{URL: "https://git.example/repo.git?token=secret"}); err == nil {
		t.Fatal("URL query accepted")
	}
	jobs := &memoryCloneJobs{}
	now := time.Now().UTC()
	first := workspaceagent.RepositoryCloneRecord{RepositoryCloneJob: workspaceagent.RepositoryCloneJob{ID: "one", Path: "repositories/repo", State: workspaceagent.RepositoryCloneQueued, CreatedAt: now, UpdatedAt: now}, UserID: "user", ConversationID: "conversation", RequestID: "request", RequestSHA256: "a"}
	if _, err := jobs.CreateRepositoryClone(t.Context(), first, 2); err != nil {
		t.Fatal(err)
	}
	first.RequestSHA256 = "b"
	if _, err := jobs.CreateRepositoryClone(t.Context(), first, 2); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("mismatch error = %v", err)
	}
}

func TestCloneWorkerAcceptsLongTransferBudgetAndExtendsLease(t *testing.T) {
	worker, err := workspaceagent.NewRepositoryCloneWorker(workspaceagent.RepositoryCloneWorkerConfig{Repository: &memoryCloneJobs{}, Application: &workspaceagent.Application{}, Principals: clonePrincipalResolver{}, WorkerID: "long-clone", Timeout: 15*time.Minute + 30*time.Second, LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if worker.ConfigPtrForTest().LeaseTTL <= worker.ConfigPtrForTest().Timeout {
		t.Fatalf("lease expires before clone: %+v", worker.ConfigForTest())
	}
}

func TestApplicationRejectsSessionRepositoryCloneForProjectOrThreadConversations(t *testing.T) {
	turns := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(turns)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemorySnapshotForCloneTest()})
	application, _ := workspaceagent.NewApplication(service, contexts, workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}})
	workspace := &blockingCloneWorkspace{called: make(chan context.Context, 1), release: make(chan struct{})}
	_ = application.SetConversationWorkspace(workspace)
	jobs := &memoryCloneJobs{}
	_ = application.SetRepositoryCloneJobs(jobs)
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}

	for _, scenario := range []struct {
		name         string
		conversation workspaceagent.Conversation
	}{
		{
			name: "project_main",
			conversation: workspaceagent.Conversation{
				ID: "project-main", UserID: "user-a", WorkspaceID: "workspace-a", ProjectID: "project-a", ProjectRole: "main",
				Type: workspaceagent.ConversationTypeAgentSession, RuntimeID: workspaceagent.DefaultMainAgentRuntime, ActionMode: workspaceagent.ActionModeSmartApproval, ActionModeRevision: 1, AgentBotID: workspaceagent.FusionBotAgentID, AgentBotRevision: 1, EnvironmentGeneration: 1,
			},
		},
		{
			name: "project_discussion",
			conversation: workspaceagent.Conversation{
				ID: "project-discussion", UserID: "user-a", WorkspaceID: "workspace-a", ProjectID: "project-a", ProjectRole: "discussion",
				Type: workspaceagent.ConversationTypeAgentSession, RuntimeID: workspaceagent.DefaultMainAgentRuntime, ActionMode: workspaceagent.ActionModeSmartApproval, ActionModeRevision: 1, AgentBotID: workspaceagent.FusionBotAgentID, AgentBotRevision: 1, EnvironmentGeneration: 1,
			},
		},
		{
			name: "execution_thread",
			conversation: workspaceagent.Conversation{
				ID: "thread-a", UserID: "user-a", WorkspaceID: "workspace-a", ProjectID: "project-a", ThreadID: "thread-a",
				Type: workspaceagent.ConversationTypeAgentSession, RuntimeID: workspaceagent.DefaultMainAgentRuntime, ActionMode: workspaceagent.ActionModeSmartApproval, ActionModeRevision: 1, AgentBotID: workspaceagent.FusionBotAgentID, AgentBotRevision: 1, EnvironmentGeneration: 1,
			},
		},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			if _, err := service.PrepareConversation(t.Context(), scenario.conversation); err != nil {
				t.Fatal(err)
			}
			_, err := application.StartConversationRepositoryClone(t.Context(), principal, workspaceagent.RepositoryCloneStartRequest{
				RepositoryCloneRequest: conversationworkspace.RepositoryCloneRequest{WorkspaceID: "workspace-a", ConversationID: scenario.conversation.ID, URL: "https://git.example.test/acme/repo.git"},
				RequestID:              "reject-" + scenario.name,
			})
			if !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
				t.Fatalf("StartConversationRepositoryClone err=%v, want %v", err, workspaceagent.ErrCapabilityUnavailable)
			}
			_, err = application.CloneConversationRepository(t.Context(), principal, conversationworkspace.RepositoryCloneRequest{
				WorkspaceID: "workspace-a", ConversationID: scenario.conversation.ID, URL: "https://git.example.test/acme/repo.git",
			})
			if !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
				t.Fatalf("CloneConversationRepository err=%v, want %v", err, workspaceagent.ErrCapabilityUnavailable)
			}
		})
	}
	if len(jobs.jobs) != 0 {
		t.Fatalf("unexpected clone jobs queued for project/thread conversations: %#v", jobs.jobs)
	}
}
