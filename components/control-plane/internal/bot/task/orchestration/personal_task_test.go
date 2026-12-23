package remotetask

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/skybotpersonal"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

type personalExecutorFixture struct {
	calls  atomic.Int32
	input  chan skybotpersonal.Inference
	finish chan struct{}
}

func (e *personalExecutorFixture) CheckModel(context.Context, string, string, string, string) error {
	return nil
}
func (e *personalExecutorFixture) Run(ctx context.Context, _ string, in skybotpersonal.Inference) (string, error) {
	e.calls.Add(1)
	e.input <- in
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-e.finish:
		return "durable personal reply", nil
	}
}
func personalFixture(t *testing.T, repository recordRepository) (*Manager, *personalExecutorFixture, taskcontract.CreateRequest) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	executor := &personalExecutorFixture{input: make(chan skybotpersonal.Inference, 10), finish: make(chan struct{})}
	m := &Manager{ctx: ctx, cancel: cancel, repository: repository, records: map[string]persistedRecord{}, now: time.Now, personalExecutor: executor, authorizeCreation: func(ctx context.Context, r CreateRequest) (context.Context, error) {
		return iam.WithPrincipal(ctx, iam.Principal{SubjectID: r.CreatedByUserID, WorkspaceIDs: []string{r.WorkspaceID}, Memberships: []iam.Membership{{WorkspaceID: r.WorkspaceID, Role: iam.WorkspaceMember}}}), nil
	}}
	t.Cleanup(func() { cancel(); m.wg.Wait() })
	return m, executor, taskcontract.CreateRequest{WorkspaceID: "personal-workspace", CreatedByUserID: "owner", Title: "Text task", ModelSource: "subscription", RuntimeID: "pi", RequirementText: "hello", IdempotencyKey: "key", ModelRef: taskcontract.ModelRef{Model: "subscription-model"}}
}
func awaitPersonalSnapshot(t *testing.T, m *Manager, id string, status TaskStatus) TaskSnapshot {
	t.Helper()
	var out TaskSnapshot
	testPollUntil(t, 5*time.Second, 10*time.Millisecond, func() bool {
		s, err := m.Snapshot(personalOwnerContext(t), "personal-workspace", id)
		if err != nil {
			t.Fatal(err)
		}
		if s.Status == status {
			out = s
			return true
		}
		return false
	}, func() {
		t.Fatal("task did not reach terminal status")
	})
	return out
}
func TestPersonalTaskCanonicalLifecycle(t *testing.T) {
	m, e, r := personalFixture(t, newMemoryRecordRepository())
	if _, err := m.Create(t.Context(), r); !errors.Is(err, taskpolicy.ErrForbidden) {
		t.Fatalf("generic create accepted subscription: %v", err)
	}
	id, err := m.CreatePersonal(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	in := <-e.input
	if in.WorkspaceID != r.WorkspaceID || in.Usage != "skybot-task" || in.Model != r.ModelRef.Model {
		t.Fatalf("unfrozen execution: %+v", in)
	}
	if replay, err := m.CreatePersonal(t.Context(), r); err != nil || replay != id {
		t.Fatalf("replay=%s %v", replay, err)
	}
	r.RequirementText = "changed"
	if _, err := m.CreatePersonal(t.Context(), r); !errors.Is(err, errCreationIdempotencyConflict) {
		t.Fatalf("changed replay accepted: %v", err)
	}
	close(e.finish)
	s := awaitPersonalSnapshot(t, m, id, TaskCompleted)
	if s.PersonalSubscription.Result != "durable personal reply" || s.RuntimeAvailable || e.calls.Load() != 1 {
		t.Fatalf("bad snapshot %+v", s)
	}
	if _, err := m.Snapshot(personalOwnerContext(t), "foreign", id); !errors.Is(err, ErrTaskNotFound) {
		t.Fatal("foreign workspace read allowed")
	}
}
func TestPersonalTaskCancellationAndNoReplay(t *testing.T) {
	m, e, r := personalFixture(t, newMemoryRecordRepository())
	id, err := m.CreatePersonal(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	<-e.input
	if err = m.CancelTask(personalOwnerContext(t), r.WorkspaceID, id, "other", ""); !errors.Is(err, taskpolicy.ErrForbidden) {
		t.Fatal("foreign cancellation accepted")
	}
	if err = m.CancelTask(personalOwnerContext(t), r.WorkspaceID, id, r.CreatedByUserID, ""); err != nil {
		t.Fatal(err)
	}
	awaitPersonalSnapshot(t, m, id, TaskCanceled)
	m.wg.Wait()
	replay, err := m.CreatePersonal(t.Context(), r)
	if err != nil || replay != id || e.calls.Load() != 1 {
		t.Fatal("canceled task replayed")
	}
}
func TestPostgresPersonalTaskDurableResultAndList(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err = iam.NewPostgresRepository(pool).Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	repository, err := NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(t.Context(), "INSERT INTO workspaces(id,name,is_public,created_at,updated_at,organization_id) VALUES('personal-workspace','Personal',false,now(),now(),'00000000-0000-4000-8000-000000000001')")
	if err != nil {
		t.Fatal(err)
	}
	m, _, r := personalFixture(t, repository)
	store := skybotpersonal.NewStore(pool)
	if err = store.Migrate(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	device := connectPersonalDevice(t, store)
	if err := m.SetPersonalTaskExecutor(store); err != nil {
		t.Fatal(err)
	}
	id, err := m.CreatePersonal(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	job := claimPersonalJob(t, store, device.Token)
	if job.Usage != "skybot-task" || job.Runtime != "pi" || job.Model != r.ModelRef.Model || job.Prompt != r.RequirementText {
		t.Fatalf("job changed: %+v", job)
	}
	if err = store.Complete(t.Context(), device.Token, job.ID, skybotpersonal.Completion{OK: true, Reply: "durable personal reply"}); err != nil {
		t.Fatal(err)
	}
	awaitPersonalSnapshot(t, m, id, TaskCompleted)
	// A new manager reconstructs the canonical record without running inference again.
	recovered, other, _ := personalFixture(t, repository)
	s, err := recovered.Snapshot(personalOwnerContext(t), r.WorkspaceID, id)
	if err != nil || s.PersonalSubscription.Result != "durable personal reply" {
		t.Fatalf("reload=%+v %v", s, err)
	}
	page, err := recovered.List(personalOwnerContext(t), taskcontract.ListQuery{WorkspaceID: r.WorkspaceID, Page: 1, Size: 20})
	if err != nil || page.Total != 1 || page.Tasks[0].Status != TaskCompleted {
		t.Fatalf("list=%+v %v", page, err)
	}
	assertPersonalPrivate(t, recovered, r.WorkspaceID, id)
	if _, err = recovered.CreatePersonal(t.Context(), r); err != nil || other.calls.Load() != 0 {
		t.Fatal("restart replayed inference")
	}
}

func personalOwnerContext(t *testing.T) context.Context {
	return iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "owner", WorkspaceIDs: []string{"personal-workspace"}, Memberships: []iam.Membership{{WorkspaceID: "personal-workspace", Role: iam.WorkspaceMember}}})
}

func connectPersonalDevice(t *testing.T, store *skybotpersonal.Store) skybotpersonal.Device {
	t.Helper()
	pairing, err := store.CreatePairing(t.Context(), "owner")
	if err != nil {
		t.Fatal(err)
	}
	device, err := store.Pair(t.Context(), pairing.Code)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.Claim(t.Context(), device.Token); err != nil {
		t.Fatal(err)
	}
	if _, err = store.RequestConnection(t.Context(), "owner", skybotpersonal.KindConnect); err != nil {
		t.Fatal(err)
	}
	job := claimPersonalJob(t, store, device.Token)
	if err = store.Complete(t.Context(), device.Token, job.ID, skybotpersonal.Completion{OK: true, Connected: true, Models: []skybotpersonal.Model{{ID: "subscription-model", Runtimes: []string{"pi", "codex"}}}}); err != nil {
		t.Fatal(err)
	}
	return device
}
func claimPersonalJob(t *testing.T, store *skybotpersonal.Store, token string) *skybotpersonal.Job {
	t.Helper()
	var out *skybotpersonal.Job
	testPollUntil(t, 5*time.Second, 10*time.Millisecond, func() bool {
		job, err := store.Claim(t.Context(), token)
		if err != nil {
			t.Fatal(err)
		}
		if job != nil {
			out = job
			return true
		}
		return false
	}, func() {
		t.Fatal("device did not receive job")
	})
	return out
}
func assertPersonalPrivate(t *testing.T, m *Manager, workspace, id string) {
	t.Helper()
	ctx := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "other", WorkspaceIDs: []string{workspace}, Memberships: []iam.Membership{{WorkspaceID: workspace, Role: iam.WorkspaceMember}}})
	if _, err := m.Snapshot(ctx, workspace, id); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("foreign snapshot: %v", err)
	}
	if _, err := m.Subscribe(ctx, workspace, id, 0); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("foreign events: %v", err)
	}
	if err := m.Delete(ctx, workspace, id); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("foreign deletion: %v", err)
	}
	if err := m.CancelTask(ctx, workspace, id, "owner", ""); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("foreign cancel: %v", err)
	}
	page, err := m.List(ctx, taskcontract.ListQuery{WorkspaceID: workspace, Page: 1, Size: 20})
	if err != nil || page.Total != 0 || len(page.Tasks) != 0 {
		t.Fatalf("private task in foreign list: %+v %v", page, err)
	}
}

func TestPersonalTaskRejectsCloudInputsAndExpiresWithoutReplay(t *testing.T) {
	m, e, r := personalFixture(t, newMemoryRecordRepository())
	for _, change := range []func(*taskcontract.CreateRequest){func(r *taskcontract.CreateRequest) { r.Repository = "owner/repo" }, func(r *taskcontract.CreateRequest) { r.FlowID = "published-flow" }, func(r *taskcontract.CreateRequest) { r.KnowledgeBaseIDs = []string{"kb"} }, func(r *taskcontract.CreateRequest) { r.RuntimeID = "automation" }} {
		invalid := r
		change(&invalid)
		if _, err := m.CreatePersonal(t.Context(), invalid); err == nil {
			t.Fatal("unsupported cloud input accepted")
		}
	}
	record := m.newPersonalRecord("interrupted-task", "digest", CreateRequest{WorkspaceID: r.WorkspaceID, CreatedByUserID: r.CreatedByUserID, ModelSource: "subscription"}, r)
	record.PersonalDeadline = time.Now().Add(-time.Minute)
	if _, err := m.repository.Create(t.Context(), record); err != nil {
		t.Fatal(err)
	}
	snapshot, err := m.Snapshot(personalOwnerContext(t), r.WorkspaceID, record.TaskID)
	if err != nil || snapshot.Status != TaskFailed || e.calls.Load() != 0 {
		t.Fatalf("interrupted task replayed: %+v %v", snapshot, err)
	}
	subscription, err := m.Subscribe(personalOwnerContext(t), r.WorkspaceID, record.TaskID, 0)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case event := <-subscription.Events:
		if event.Type != "task.failed" || event.Snapshot.Status != TaskFailed {
			t.Fatalf("bad terminal replay: %+v", event)
		}
	case <-time.After(time.Second):
		t.Fatal("missing terminal event")
	}
}
