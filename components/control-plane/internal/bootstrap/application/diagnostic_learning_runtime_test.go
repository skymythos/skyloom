package application

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	memorytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/personalmemory"

	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store/memstore"

	recordstest "github.com/SkyMythos-ai/fusion-harness/libraries/testkit/records"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/diagnosticexecution"
	diagnosticexecutiontest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/diagnosticexecutiontest"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
)

type diagnosticRuntimeRepository struct {
	diagnosticexecution.Repository
	claims, finishes int
	lease            time.Duration
	limit            int
	settleErr        error
	claimErr         error
	purgeErr         error
	originErr        error
	settleContextErr error
	settleBudget     time.Duration
}

func (r *diagnosticRuntimeRepository) ClaimPending(ctx context.Context, token string, now, until time.Time, limit int) ([]diagnosticexecution.Receipt, error) {
	r.claims++
	r.lease, r.limit = until.Sub(now), limit
	if r.claimErr != nil {
		return nil, r.claimErr
	}
	return r.Repository.ClaimPending(ctx, token, now, until, limit)
}
func (r *diagnosticRuntimeRepository) FinishLearning(ctx context.Context, id, token string, now time.Time, state string) error {
	r.finishes++
	r.settleContextErr = ctx.Err()
	if deadline, ok := ctx.Deadline(); ok {
		r.settleBudget = time.Until(deadline)
	}
	if r.settleErr != nil {
		return r.settleErr
	}
	return r.Repository.FinishLearning(ctx, id, token, now, state)
}
func (r *diagnosticRuntimeRepository) Expired(ctx context.Context, now time.Time, limit int) ([]diagnosticexecution.Receipt, error) {
	if r.purgeErr != nil {
		return nil, r.purgeErr
	}
	return r.Repository.Expired(ctx, now, limit)
}
func (r *diagnosticRuntimeRepository) ForOrigin(ctx context.Context, query diagnosticexecution.OriginQuery) ([]diagnosticexecution.Receipt, error) {
	if r.originErr != nil {
		return nil, r.originErr
	}
	return r.Repository.ForOrigin(ctx, query)
}

type diagnosticRuntimeBodies struct{ deleted []string }

func (*diagnosticRuntimeBodies) Put(context.Context, string, []byte, string) (string, error) {
	return "", errors.New("unexpected body write")
}
func (*diagnosticRuntimeBodies) Get(context.Context, string, int64) ([]byte, error) {
	return nil, errors.New("unexpected body read")
}
func (b *diagnosticRuntimeBodies) Delete(_ context.Context, ref string) error {
	b.deleted = append(b.deleted, ref)
	return nil
}

type diagnosticRuntimeDirectory struct{}

func (diagnosticRuntimeDirectory) EnsureRoot(context.Context, iam.Principal) (employee.Instance, error) {
	return employee.Instance{EmployeeID: "current-root", OwnerUserID: "owner", Kind: employee.Root}, nil
}
func (diagnosticRuntimeDirectory) Get(_ context.Context, p iam.Principal, id string, _ employee.ExecutionScope) (employee.View, error) {
	if p.SubjectID != "owner" || id != "frozen-employee" {
		return employee.View{}, employee.ErrForbidden
	}
	return employee.View{Instance: employee.Instance{EmployeeID: id, OwnerUserID: p.SubjectID, Kind: employee.Professional, Lifecycle: employee.Active}}, nil
}

type diagnosticRuntimeSources struct {
	chat       *learningChatFake
	method     *employee.ExecutableMethod
	resolved   []employeelearning.Source
	adoptions  []employeelearning.Source
	resolveErr error
	resolve    func(context.Context) error
}

func (s *diagnosticRuntimeSources) Resolve(ctx context.Context, _ iam.Principal, source employeelearning.Source) (employeelearning.ResolvedSource, error) {
	s.resolved = append(s.resolved, source)
	if s.resolveErr != nil {
		return employeelearning.ResolvedSource{}, s.resolveErr
	}
	if s.resolve != nil {
		if err := s.resolve(ctx); err != nil {
			return employeelearning.ResolvedSource{}, err
		}
	}
	return employeelearning.ResolvedSource{EmployeeID: "frozen-employee", WorkID: "work:" + source.TurnID, Outcome: "unknown", Text: "仅在提炼时读取的诊断摘要。", Executable: s.method}, nil
}
func (s *diagnosticRuntimeSources) ResolveAdoption(_ context.Context, _ iam.Principal, source employeelearning.Source, _ string, revision uint64) (employeelearning.AdoptionProof, error) {
	s.adoptions = append(s.adoptions, source)
	receipt, supported := diagnosticUserValidation(s.chat.detail, source.DiagnosticExecutionID)
	m := s.method
	return employeelearning.AdoptionProof{Loaded: supported, Applied: supported, DiagnosticVerified: supported, WorkID: "work:" + source.TurnID, EntryRevision: revision, ReceiptID: receipt, ArtifactDigest: "accepted-artifact", DiagnosticExecutionID: source.DiagnosticExecutionID, DiagnosticDelegationID: source.DiagnosticDelegationID, SourceDigest: m.SourceDigest, CompiledDigest: m.CompiledDigest, RuntimeDigest: m.RuntimeDigest, SDKVersion: m.SDKVersion}, nil
}

type diagnosticRuntimeDistiller struct {
	calls int
	err   error
	hook  func()
}

func (d *diagnosticRuntimeDistiller) Distill(context.Context, personalmemory.DistillationRequest) ([]personalmemory.CandidateDraft, error) {
	d.calls++
	if d.hook != nil {
		d.hook()
	}
	return []personalmemory.CandidateDraft{{Title: "核对诊断结果", Content: "以独立请求回执核对诊断结论。"}}, d.err
}

type diagnosticRuntimeFixture struct {
	runtime   diagnosticLearningRuntime
	repo      *diagnosticRuntimeRepository
	bodies    *diagnosticRuntimeBodies
	chat      *learningChatFake
	principal *learningPrincipalsFake
	sources   *diagnosticRuntimeSources
	distiller *diagnosticRuntimeDistiller
	now       time.Time
}

func newDiagnosticRuntimeFixture(t *testing.T) *diagnosticRuntimeFixture {
	memStore := memstore.New()

	t.Helper()
	f := &diagnosticRuntimeFixture{repo: &diagnosticRuntimeRepository{Repository: diagnosticexecutiontest.NewMemoryRepository()}, bodies: &diagnosticRuntimeBodies{}, chat: &learningChatFake{}, distiller: &diagnosticRuntimeDistiller{}, now: time.Now().UTC()}
	f.principal = &learningPrincipalsFake{p: iam.Principal{SubjectID: "owner", Status: iam.UserActive, WorkspaceIDs: []string{"ws"}}}
	f.chat.detail.Conversation = workspaceagent.Conversation{ID: "conversation", WorkspaceID: "ws", ProjectID: "project", UserID: "owner", Type: workspaceagent.ConversationTypeAssistantChat}
	f.sources = &diagnosticRuntimeSources{chat: f.chat, method: &employee.ExecutableMethod{ArtifactRef: "private-source", SourceDigest: strings.Repeat("a", 64), CompiledDigest: strings.Repeat("b", 64), RuntimeDigest: strings.Repeat("c", 64), SDKVersion: "1", EntryPoint: "default", InputSchema: []byte(`{"type":"object"}`)}}
	backend, err := recordstest.New(recordstest.Config{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	learning, err := employeelearning.New(employeelearning.Config{Memory: memStore, Records: backend, Employees: diagnosticRuntimeDirectory{}, Sources: f.sources, Distiller: memorytest.NativeDistiller(memStore, f.distiller)})
	if err != nil {
		t.Fatal(err)
	}
	executions := &diagnosticexecution.Service{Repository: f.repo, Bodies: f.bodies, Now: func() time.Time { return f.now }, Authorize: func(context.Context, diagnosticexecution.Scope) error { return nil }}
	f.runtime = diagnosticLearningRuntime{executions: executions, principals: f.principal, sources: employeeLearningSources{chat: f.chat, employees: diagnosticRuntimeDirectory{}}, learning: learning}
	return f
}

func (f *diagnosticRuntimeFixture) add(t *testing.T, number int, turn string) diagnosticexecution.Receipt {
	t.Helper()
	f.chat.detail.Turns = append(f.chat.detail.Turns, workspaceagent.Turn{ID: turn, ConversationID: "conversation", WorkspaceID: "ws", UserID: "owner", Status: workspaceagent.TurnSucceeded, Instructions: &workspaceagent.InstructionSnapshot{Sources: []workspaceagent.InstructionSource{{Kind: "employee_identity", ID: "frozen-employee", Enabled: true}}}})
	receipt := diagnosticexecution.Receipt{ID: fmt.Sprintf("%03d", number), Scope: diagnosticexecution.Scope{UserID: "owner", DelegationID: fmt.Sprintf("delegation-%d", number), ContextID: "context", Target: sandboxdiagnostic.Target{WorkspaceID: "ws", ID: "sandbox", Generation: 1}, Origin: sandboxdiagnostic.Origin{ConversationID: "conversation", TurnID: turn, ProjectID: "project", AudienceKind: "personal", AudienceID: "owner"}}, ExecutionID: fmt.Sprintf("%032x", number+1), Phase: "terminal", Digest: "digest", BodyRef: "private-body", State: "completed", Ready: true, CreatedAt: f.now, ExpiresAt: f.now.Add(24 * time.Hour), LearningState: "pending"}
	saved, err := f.repo.Insert(t.Context(), receipt)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

func (f *diagnosticRuntimeFixture) state(t *testing.T, id string) string {
	t.Helper()
	receipt, err := f.repo.Get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return receipt.LearningState
}

func TestDiagnosticLearningRuntimeClaimsOriginalEmployeeAndRetries(t *testing.T) {
	t.Parallel()
	f := newDiagnosticRuntimeFixture(t)
	receipt := f.add(t, 1, "original")
	f.distiller.err = errors.New("temporary distillation failure")
	var budget time.Duration
	f.sources.resolve = func(ctx context.Context) error {
		deadline, ok := ctx.Deadline()
		if !ok {
			return errors.New("missing work deadline")
		}
		budget = time.Until(deadline)
		return nil
	}
	if err := f.runtime.reconcile(t.Context()); !errors.Is(err, f.distiller.err) || f.state(t, receipt.ID) != "pending" {
		t.Fatalf("failed learning acknowledged: %v", err)
	}
	if f.repo.lease != 5*time.Minute || f.repo.limit != 1 {
		t.Fatalf("unbounded lease or batch: %+v", f.repo)
	}
	if budget < 3*time.Minute || budget > 4*time.Minute {
		t.Fatalf("wrong processing deadline: %v", budget)
	}
	f.sources.resolve = nil
	f.distiller.err = nil
	if err := f.runtime.reconcile(t.Context()); err != nil || f.state(t, receipt.ID) != "completed" {
		t.Fatalf("retry failed: %v", err)
	}
	page, err := f.runtime.learning.Experience(t.Context(), f.principal.p, employee.ExperienceQuery{EmployeeID: "frozen-employee"})
	if err != nil || len(page.Items) != 1 || page.Items[0].State != "candidate" {
		t.Fatalf("original employee lost: %+v %v", page, err)
	}
	for _, source := range f.sources.resolved {
		if source != diagnosticLearningSource(receipt) || source.DelegationID != "" {
			t.Fatalf("diagnostic source changed: %+v", source)
		}
	}
	if err := f.runtime.reconcile(t.Context()); err != nil || f.distiller.calls != 2 {
		t.Fatalf("completed work redistilled: %d %v", f.distiller.calls, err)
	}
}

func TestDiagnosticLearningRuntimeSettlesCancellationAndExpiredLease(t *testing.T) {
	t.Parallel()
	f := newDiagnosticRuntimeFixture(t)
	receipt := f.add(t, 1, "original")
	leased, err := f.runtime.executions.ClaimPending(t.Context(), "crashed-worker", 5*time.Minute, 1)
	if err != nil || len(leased) != 1 {
		t.Fatal(err)
	}
	if err := f.runtime.reconcile(t.Context()); err != nil || f.distiller.calls != 0 {
		t.Fatalf("live lease stolen: %v", err)
	}
	f.now = f.now.Add(6 * time.Minute)
	ctx, cancel := context.WithCancel(t.Context())
	f.distiller.err, f.distiller.hook = context.Canceled, cancel
	if err := f.runtime.reconcile(ctx); !errors.Is(err, context.Canceled) || f.state(t, receipt.ID) != "pending" {
		t.Fatalf("cancelled attempt lost retry: %v", err)
	}
	if f.repo.settleContextErr != nil || f.repo.settleBudget <= 0 || f.repo.settleBudget > 5*time.Second {
		t.Fatalf("settle inherited cancelled context or wrong budget: %+v", f.repo)
	}
	if err := f.runtime.executions.CompleteLearning(t.Context(), receipt.ID, leased[0].LeaseToken, "completed"); !errors.Is(err, diagnosticexecution.ErrLeaseLost) {
		t.Fatalf("stale lease acknowledged: %v", err)
	}
}

func TestDiagnosticLearningRuntimeWaitsForStableOriginTurn(t *testing.T) {
	t.Parallel()
	f := newDiagnosticRuntimeFixture(t)
	receipt := f.add(t, 1, "original")
	f.chat.detail.Turns[0].Status = workspaceagent.TurnRunning
	if err := f.runtime.reconcile(t.Context()); !errors.Is(err, employee.ErrNotReady) || f.state(t, receipt.ID) != "pending" || len(f.sources.resolved) != 0 {
		t.Fatalf("unfinished origin frozen into evidence: %v", err)
	}
	f.chat.detail.Turns[0].Status = workspaceagent.TurnSucceeded
	if err := f.runtime.reconcile(t.Context()); err != nil || f.state(t, receipt.ID) != "completed" || f.distiller.calls != 1 {
		t.Fatalf("terminal origin not retried: %v", err)
	}
}

func TestDiagnosticLearningRuntimeDisabledStillPurges(t *testing.T) {
	t.Parallel()
	f := newDiagnosticRuntimeFixture(t)
	receipt := f.add(t, 1, "original")
	receipt.ID, receipt.ExpiresAt = "expired", time.Now().Add(-2*time.Minute)
	if _, err := f.repo.Insert(t.Context(), receipt); err != nil {
		t.Fatal(err)
	}
	f.runtime.runtimeDisabled = true
	if err := f.runtime.reconcile(t.Context()); err != nil || f.repo.claims != 0 || f.distiller.calls != 0 || len(f.bodies.deleted) != 1 {
		t.Fatalf("disabled cleanup/claim failed: %v %+v", err, f.repo)
	}
	if _, err := f.repo.Get(t.Context(), "expired"); !errors.Is(err, diagnosticexecution.ErrNotFound) {
		t.Fatalf("expired metadata not purged: %v", err)
	}
	if err := f.runtime.reconcileConversation(t.Context(), f.principal.p, "ws", "conversation"); err != nil || len(f.sources.adoptions) != 0 {
		t.Fatalf("disabled runtime reconciled feedback: %v", err)
	}
}

func TestDiagnosticLearningRuntimeLateFeedbackReconcilesWithoutDistillation(t *testing.T) {
	t.Parallel()
	f := newDiagnosticRuntimeFixture(t)
	f.add(t, 1, "original")
	if err := f.runtime.reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	next := f.add(t, 2, "independent-work")
	feedback := diagnosticFeedbackDetail("诊断验证通过 " + next.ExecutionID)
	feedback.Conversation = f.chat.detail.Conversation
	feedback.Messages[0].ConversationID, feedback.Turns[0].ConversationID = "conversation", "conversation"
	feedback.Turns[0].WorkspaceID = "ws"
	f.chat.detail.Messages = append(f.chat.detail.Messages, feedback.Messages...)
	f.chat.detail.Turns = append(f.chat.detail.Turns, feedback.Turns...)
	if err := f.runtime.reconcileConversation(t.Context(), f.principal.p, "ws", "conversation"); err != nil {
		t.Fatal(err)
	}
	page, err := f.runtime.learning.Experience(t.Context(), f.principal.p, employee.ExperienceQuery{EmployeeID: "frozen-employee", State: "active"})
	if err != nil || len(page.Items) != 1 || f.distiller.calls != 1 {
		t.Fatalf("late feedback did not validate original employee or redistilled: %+v calls=%d %v", page, f.distiller.calls, err)
	}
}

func TestDiagnosticLearningRuntimeTraversesFilteredOriginPages(t *testing.T) {
	t.Parallel()
	f := newDiagnosticRuntimeFixture(t)
	f.add(t, 0, "original")
	if err := f.runtime.reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 101; i++ {
		f.add(t, i, fmt.Sprintf("turn-%d", i))
	}
	f.runtime.executions.Authorize = func(_ context.Context, scope diagnosticexecution.Scope) error {
		if scope.Origin.TurnID != "turn-101" {
			return diagnosticexecution.ErrDenied
		}
		return nil
	}
	f.sources.adoptions = nil
	if err := f.runtime.reconcileConversation(t.Context(), f.principal.p, "ws", "conversation"); err != nil {
		t.Fatal(err)
	}
	if len(f.sources.adoptions) != 1 || f.sources.adoptions[0].TurnID != "turn-101" || f.distiller.calls != 1 {
		t.Fatalf("filtered first page hid later authorized execution: %+v", f.sources.adoptions)
	}
}

func TestDiagnosticLearningRuntimeSurfacesDependenciesAndSkipsRevokedSources(t *testing.T) {
	t.Parallel()
	f := newDiagnosticRuntimeFixture(t)
	receipt := f.add(t, 1, "original")
	failure := errors.New("temporary dependency failure")
	f.repo.purgeErr = failure
	if err := f.runtime.reconcile(t.Context()); !errors.Is(err, failure) || f.repo.claims != 0 {
		t.Fatalf("cleanup failure masked: %v", err)
	}
	f.repo.purgeErr, f.repo.claimErr = nil, failure
	if err := f.runtime.reconcile(t.Context()); !errors.Is(err, failure) {
		t.Fatalf("claim failure masked: %v", err)
	}
	f.repo.claimErr = nil
	f.sources.resolveErr = failure
	if err := f.runtime.reconcile(t.Context()); !errors.Is(err, failure) || f.state(t, receipt.ID) != "pending" {
		t.Fatalf("capture failure lost retry: %v", err)
	}
	f.sources.resolveErr = nil
	f.chat.err = workspaceagent.ErrNotFound
	if err := f.runtime.reconcile(t.Context()); err != nil || f.state(t, receipt.ID) != "skipped" {
		t.Fatalf("deleted source not skipped: %v", err)
	}
	f.repo.originErr = failure
	if err := f.runtime.reconcileConversation(t.Context(), f.principal.p, "ws", "conversation"); !errors.Is(err, failure) {
		t.Fatalf("history failure masked: %v", err)
	}
	if err := f.runtime.reconcileConversation(t.Context(), f.principal.p, "foreign", "conversation"); !errors.Is(err, employee.ErrForbidden) {
		t.Fatalf("foreign workspace accepted: %v", err)
	}
	f.runtime.learning = nil
	if err := f.runtime.reconcile(t.Context()); !errors.Is(err, employee.ErrUnavailable) {
		t.Fatalf("missing learning dependency masked: %v", err)
	}
	if err := f.runtime.reconcileConversation(t.Context(), f.principal.p, "ws", "conversation"); !errors.Is(err, employee.ErrUnavailable) {
		t.Fatalf("missing feedback dependency masked: %v", err)
	}
}

func TestDiagnosticLearningRuntimePrincipalAndLeaseFailuresStayVisible(t *testing.T) {
	t.Parallel()
	f := newDiagnosticRuntimeFixture(t)
	receipt := f.add(t, 1, "original")
	f.principal.p.SubjectID = "foreign-owner"
	if err := f.runtime.reconcile(t.Context()); err != nil || f.state(t, receipt.ID) != "skipped" || f.distiller.calls != 0 {
		t.Fatalf("foreign owner learned source: %v", err)
	}
	f.principal.p.SubjectID = "owner"
	receipt = f.add(t, 2, "another-work")
	f.repo.settleErr = diagnosticexecution.ErrLeaseLost
	if err := f.runtime.reconcile(t.Context()); !errors.Is(err, diagnosticexecution.ErrLeaseLost) || f.state(t, receipt.ID) != "leased" {
		t.Fatalf("lost lease treated as completed: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	runDiagnosticLearning(ctx, &diagnosticLearningRuntime{})
	runDiagnosticLearning(ctx, nil)
	if err := (diagnosticLearningRuntime{}).reconcileConversation(t.Context(), f.principal.p, "ws", "conversation"); err != nil {
		t.Fatalf("unconfigured optional runtime failed: %v", err)
	}
}

func TestDiagnosticLearningRuntimeBackoffIsBoundedAndResets(t *testing.T) {
	t.Parallel()
	err := errors.New("retry")
	delay := time.Duration(0)
	for range 10 {
		delay = diagnosticLearningDelay(err, delay)
		if delay < 5*time.Second || delay > time.Minute {
			t.Fatalf("unbounded retry delay: %v", delay)
		}
	}
	if delay != time.Minute || diagnosticLearningDelay(nil, delay) != 5*time.Second {
		t.Fatalf("retry delay failed to cap/reset: %v", delay)
	}
}
