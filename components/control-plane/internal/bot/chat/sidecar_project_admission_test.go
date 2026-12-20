package workspaceagent_test

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

type pausedSidecarModels struct {
	workerModelResolver
	ready, resume chan struct{}
}

func (m *pausedSidecarModels) Resolve(ctx context.Context, lock workspaceagent.ModelLock) (modelconfig.FrozenModel, error) {
	close(m.ready)
	select {
	case <-m.resume:
		return m.workerModelResolver.Resolve(ctx, lock)
	case <-ctx.Done():
		return modelconfig.FrozenModel{}, ctx.Err()
	}
}

type projectSidecarProbe struct {
	calls           atomic.Int32
	started, resume chan struct{}
}

func (p *projectSidecarProbe) RunAgentSidecar(ctx context.Context, _ identity.Principal, _ agentbotv1.SidecarRunRequest) (agentbotv1.Event, error) {
	p.calls.Add(1)
	if p.started != nil {
		close(p.started)
		select {
		case <-p.resume:
		case <-ctx.Done():
			return agentbotv1.Event{}, ctx.Err()
		}
	}
	return agentbotv1.Event{Text: "answer", Kind: "completed"}, nil
}
func (p *projectSidecarProbe) Run(context.Context, agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	p.calls.Add(1)
	return agentruntime.RuntimeResult{Text: "answer"}, nil
}

func newProjectSidecarAdmissionFixture(t *testing.T, kind workspaceagent.ConversationType, models workspaceagent.ModelResolver, probe *projectSidecarProbe) (*workspaceagent.Application, *workspaceagent.PostgresRepository, identity.Principal, workspaceagent.SidecarSendRequest) {
	t.Helper()
	db, _, ws, user := newPostgresFixture(t, "sidecar-purge")
	memory := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(memory)
	app := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: service, Models: models, Dispatches: db})
	if err := app.SetSidecar(workspaceagent.SidecarConfig{Runtime: probe, AgentSessions: probe, RuntimeBudget: agentruntime.RuntimeBudget{Timeout: time.Minute}}); err != nil {
		t.Fatal(err)
	}
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: ws, UserID: user, Text: "parent", IdempotencyKey: "parent", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock, ConversationType: kind, RuntimeID: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	memory.Mu.Lock()
	c := memory.Conversations[accepted.Conversation.ID]
	c.ProjectID = "project"
	memory.Conversations[c.ID] = c
	memory.Mu.Unlock()
	principal := identity.Principal{SubjectID: user, WorkspaceIDs: []string{ws}}
	return app, db, principal, workspaceagent.SidecarSendRequest{WorkspaceID: ws, ParentConversationID: c.ID, ParentMessageID: accepted.Message.ID, Text: "explain"}
}

func TestProjectSidecarPreparedBeforeParentDeletionCannotStart(t *testing.T) {
	for _, kind := range []workspaceagent.ConversationType{workspaceagent.ConversationTypeAgentSession, workspaceagent.ConversationTypeAssistantChat} {
		t.Run(string(kind), func(t *testing.T) {
			models := &pausedSidecarModels{workerModelResolver: workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, Model: "test"}}, ready: make(chan struct{}), resume: make(chan struct{})}
			probe := &projectSidecarProbe{}
			app, _, p, q := newProjectSidecarAdmissionFixture(t, kind, models, probe)
			done := make(chan error, 1)
			go func() { _, err := app.SendSidecar(t.Context(), p, q); done <- err }()
			<-models.ready // A已经读取会话/ProjectID，暂停在模型解析；尚未调用任何运行时。
			memory := app.TurnsForTest().RepositoryForTest().(*chattest.MemoryRepository)
			memory.Mu.Lock()
			delete(memory.Conversations, q.ParentConversationID)
			memory.Mu.Unlock()
			close(models.resume)
			if err := <-done; !errors.Is(err, workspaceagent.ErrNotFound) {
				t.Fatalf("late sidecar=%v", err)
			}
			if probe.calls.Load() != 0 {
				t.Fatal("sidecar reached runtime after permanent purge")
			}
		})
	}
}

func TestProjectSidecarRunningCallDoesNotHoldCentralProjectLock(t *testing.T) {
	models := workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, Model: "test"}}
	probe := &projectSidecarProbe{started: make(chan struct{}), resume: make(chan struct{})}
	app, db, p, q := newProjectSidecarAdmissionFixture(t, workspaceagent.ConversationTypeAgentSession, models, probe)
	done := make(chan error, 1)
	go func() { _, err := app.SendSidecar(t.Context(), p, q); done <- err }()
	<-probe.started
	defer func() {
		close(probe.resume)
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	scope := workspaceagent.ProjectScope(p.SubjectID, q.WorkspaceID, "project")
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := projectMetadataAdmission(ctx, db, scope); err != nil {
		t.Fatalf("running Sidecar retained central project lock: %v", err)
	}
}

func TestProjectSidecarStartDoesNotWaitForCentralMetadataLock(t *testing.T) {
	for _, kind := range []workspaceagent.ConversationType{workspaceagent.ConversationTypeAgentSession, workspaceagent.ConversationTypeAssistantChat} {
		t.Run(string(kind), func(t *testing.T) {
			models := workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, Model: "test"}}
			probe := &projectSidecarProbe{}
			app, db, p, q := newProjectSidecarAdmissionFixture(t, kind, models, probe)
			tx, err := db.PoolForTest().Begin(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(t.Context()) }()
			if err = workspaceagent.LockProjectMutation(t.Context(), tx, workspaceagent.ProjectScope(p.SubjectID, q.WorkspaceID, "project")); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			if _, err = app.SendSidecar(ctx, p, q); err != nil {
				t.Fatalf("Sidecar start waited for central metadata lock: %v", err)
			}
			if probe.calls.Load() != 1 {
				t.Fatal("Sidecar runtime did not execute")
			}
		})
	}
}

func TestProjectSidecarRechecksParentBindingInsideAdmission(t *testing.T) {
	for _, remove := range []bool{false, true} {
		t.Run(fmt.Sprint(remove), func(t *testing.T) {
			models := &pausedSidecarModels{workerModelResolver: workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, Model: "test"}}, ready: make(chan struct{}), resume: make(chan struct{})}
			probe := &projectSidecarProbe{}
			app, _, p, q := newProjectSidecarAdmissionFixture(t, workspaceagent.ConversationTypeAgentSession, models, probe)
			done := make(chan error, 1)
			go func() { _, err := app.SendSidecar(t.Context(), p, q); done <- err }()
			<-models.ready
			memory := app.TurnsForTest().RepositoryForTest().(*chattest.MemoryRepository)
			memory.Mu.Lock()
			if remove {
				delete(memory.Conversations, q.ParentConversationID)
			} else {
				c := memory.Conversations[q.ParentConversationID]
				c.ProjectID = "other-project"
				memory.Conversations[c.ID] = c
			}
			memory.Mu.Unlock()
			close(models.resume)
			want := workspaceagent.ErrConflict
			if remove {
				want = workspaceagent.ErrNotFound
			}
			if err := <-done; !errors.Is(err, want) {
				t.Fatalf("changed parent=%v want=%v", err, want)
			}
			if probe.calls.Load() != 0 {
				t.Fatal("sidecar used stale parent binding")
			}
		})
	}
}
