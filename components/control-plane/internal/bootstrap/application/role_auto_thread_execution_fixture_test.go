package application

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/jackc/pgx/v5/pgxpool"
)

type threadWorkFaultTransport struct {
	next   workspaceagent.LocalConversationTransport
	mu     sync.Mutex
	before func(context.Context, api.Request) error
	lose   bool
	pins   []executionenvironment.RuntimeConstraint
}

func (f *threadWorkFaultTransport) CallAgentConversation(ctx context.Context, owner string, q api.Request) (api.Response, error) {
	if q.Operation != "accept" || q.Accept == nil || q.Accept.ThreadSourceTurnID == "" {
		return f.next.CallAgentConversation(ctx, owner, q)
	}
	f.mu.Lock()
	before, lose := f.before, f.lose
	f.before, f.lose = nil, false
	pin, ok := executionenvironment.RuntimeConstraintFromContext(ctx)
	if ok {
		f.pins = append(f.pins, pin)
	}
	f.mu.Unlock()
	if !ok || pin.EnvironmentID != "thread-fixture-env" || pin.Generation != 7 {
		return api.Response{}, errors.New("unbound Thread execution target")
	}
	if before != nil {
		if err := before(ctx, q); err != nil {
			return api.Response{}, err
		}
	}
	response, err := f.next.CallAgentConversation(ctx, owner, q)
	if lose && err == nil {
		return api.Response{}, errors.New("accepted response lost")
	}
	return response, err
}

type threadWorkRunnerFixture struct {
	t         *testing.T
	runner    *projectThreadRunnerFixture
	transport *threadWorkFaultTransport
	pool      *pgxpool.Pool
	auto      *roleAutoRuntime
	root      collaborationrun.Root
	source    workspaceagent.Acceptance
	seed      projectThreadSeed
}

func newThreadWorkRunnerFixture(t *testing.T) *threadWorkRunnerFixture {
	return newThreadWorkRunnerFixtureWithSetup(t, nil)
}

func newThreadWorkRunnerFixtureWithSetup(t *testing.T, setup func(*projectThreadRunnerFixture)) *threadWorkRunnerFixture {
	t.Helper()
	t.Setenv("FUSION_THREAD_WORK_BARRIERS", "1")
	fault := &threadWorkFaultTransport{}
	f := newProjectThreadRunnerFixtureWithTransport(t, func(next workspaceagent.LocalConversationTransport) workspaceagent.LocalConversationTransport {
		fault.next = next
		return fault
	})
	if setup != nil {
		setup(f)
	}
	w := &threadWorkRunnerFixture{t: t, runner: f, transport: fault}
	f.request(http.MethodPost, "projects/create", map[string]any{"workspaceId": "workspace", "name": "受监督Thread", "kind": "project"}, 200, &w.seed.Project)
	var detail workspaceagent.ConversationDetail
	f.request(http.MethodPost, "conversation-prepare", map[string]any{"workspaceId": "workspace", "projectId": w.seed.Project.ID, "runtimeId": "codex"}, 200, &detail)
	w.seed.Main = detail.Conversation
	f.request(http.MethodPost, "project-main-bind", map[string]any{"workspaceId": "workspace", "projectId": w.seed.Project.ID, "conversationId": w.seed.Main.ID}, 200, &w.seed.Project)
	w.seed.First = f.createThread(w.seed, "受监督执行", []string{})
	w.source = w.submit(w.seed.Main.ID, "source", "[thread-work:hold] source", "")
	w.marker(w.source.Turn.ID, "started")
	w.configure()
	return w
}

func (w *threadWorkRunnerFixture) configure() {
	t := w.t
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repo, err := collaborationrun.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = repo.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	authority, principals, _, _, _ := autoAuthorityFixture()
	principals.principal = w.runner.owner
	authority.chat, authority.now = w.runner.app, repo.Now
	if w.runner.identities != nil {
		authority.principals, authority.users = w.runner.identities, w.runner.users
	}
	service, err := collaborationrun.New(collaborationrun.Config{BudgetMode: collaborationrun.BudgetNone, Repository: repo, Authority: authority, Targets: authority, Checker: authority, ProofMaxAge: time.Minute, LeaseTTL: time.Minute, Owner: "thread-work-runner"})
	if err != nil {
		t.Fatal(err)
	}
	root, err := service.OpenRoot(t.Context(), w.runner.owner, collaborationrun.OpenRootRequest{Proof: collaborationrun.RootProofRequest{Source: collaborationrun.SourceWebTurn, WorkspaceID: "workspace", ConversationID: w.seed.Main.ID, TurnID: w.source.Turn.ID}, ContractVersion: collaborationrun.ContractFusionBot, CoordinatorSessionID: w.seed.Main.ID})
	if err != nil {
		t.Fatal(err)
	}
	a := &roleAutoRuntime{repo: repo, service: service, authority: authority, conversations: w.runner.app, ack: w.runner.local, mainTargets: threadMainTarget{owner: w.runner.owner.SubjectID}}
	a.reclamation, err = conversationworkspace.NewExecutionReclaimer(a.authorizeExecutionReclamation, func(_ context.Context, binding conversationworkspace.RegisteredTurn) (conversationworkspace.RuntimeAccess, error) {
		if binding.OwnerUserID != w.runner.owner.SubjectID || binding.TargetID != "thread-fixture-env" || binding.TargetKind != string(collaborationrun.TargetDevelopmentEnvironment) || binding.Generation != 7 {
			return conversationworkspace.RuntimeAccess{}, conversationworkspace.ErrForbidden
		}
		return conversationworkspace.RuntimeAccess{RuntimeEndpoint: conversationworkspace.RuntimeEndpoint{BaseURL: "http://" + w.runner.address.Load().(string), Generation: 7}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = a.bindNativeTurn(t.Context(), w.runner.owner, root, w.source.Turn.ID); err != nil {
		t.Fatal(err)
	}
	if err = w.runner.local.SetThreadWorkAdmission(a); err != nil {
		t.Fatal(err)
	}
	w.auto, w.root, w.pool = a, root, pool
}

func (w *threadWorkRunnerFixture) request(conversation, key, text, source string) workspaceagent.SubmitTurnRequest {
	return workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace", ProjectID: w.seed.Project.ID, ConversationID: conversation, IdempotencyKey: key, Text: text, ConversationType: workspaceagent.ConversationTypeAgentSession, ThreadSourceTurnID: source}
}

func (w *threadWorkRunnerFixture) submit(conversation, key, text, source string) workspaceagent.Acceptance {
	w.t.Helper()
	value, err := w.runner.app.SubmitTurn(w.t.Context(), w.runner.owner, w.request(conversation, key, text, source))
	if err != nil {
		w.t.Fatal(err)
	}
	return value
}

func (w *threadWorkRunnerFixture) marker(id, suffix string) {
	w.t.Helper()
	threadWorkEventually(w.t, func() bool {
		_, err := os.Stat(filepath.Join(w.runner.data, "barriers", id+"."+suffix))
		return err == nil
	})
}

func (w *threadWorkRunnerFixture) release(id string) {
	w.t.Helper()
	if err := os.WriteFile(filepath.Join(w.runner.data, "barriers", id+".release"), nil, 0o600); err != nil {
		w.t.Fatal(err)
	}
}

func threadWorkEventually(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.NewTimer(4 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		if condition() {
			return
		}
		select {
		case <-ticker.C:
		case <-deadline.C:
			t.Fatal("Thread execution condition timed out")
		}
	}
}

func (w *threadWorkRunnerFixture) execution() collaborationrun.ThreadExecution {
	w.t.Helper()
	var id string
	if err := w.pool.QueryRow(w.t.Context(), `SELECT id FROM collaboration_thread_executions WHERE root_id=$1 ORDER BY id LIMIT 1`, w.root.ID).Scan(&id); err != nil {
		w.t.Fatal(err)
	}
	value, err := w.auto.repo.ThreadExecution(w.t.Context(), id)
	if err != nil {
		w.t.Fatal(err)
	}
	return value
}

func (w *threadWorkRunnerFixture) slots(want int) {
	w.t.Helper()
	root, err := w.auto.repo.GetRoot(w.t.Context(), w.root.ID)
	if err != nil || root.ActiveCount != want {
		w.t.Fatalf("slots=%d want=%d err=%v", root.ActiveCount, want, err)
	}
}

func (w *threadWorkRunnerFixture) finishMother() {
	w.t.Helper()
	w.release(w.source.Turn.ID)
	threadWorkEventually(w.t, func() bool {
		detail, err := w.runner.app.GetConversation(w.t.Context(), w.runner.owner, "workspace", w.seed.Main.ID)
		return err == nil && len(detail.Turns) > 0 && detail.Turns[0].Status == workspaceagent.TurnSucceeded
	})
	root, err := w.auto.repo.GetRoot(w.t.Context(), w.root.ID)
	if err != nil {
		w.t.Fatal(err)
	}
	if err = w.auto.advanceNativeMain(w.t.Context(), root); err != nil {
		w.t.Fatal(err)
	}
}

func (w *threadWorkRunnerFixture) stop() {
	w.t.Helper()
	if _, _, err := w.auto.repo.RequestStop(w.t.Context(), w.root.ID, collaborationrun.StopCancel, "owner stop"); err != nil {
		w.t.Fatal(err)
	}
}

func (w *threadWorkRunnerFixture) drain() {
	w.t.Helper()
	threadWorkEventually(w.t, func() bool {
		_ = w.auto.reconcileThreadExecutions(w.t.Context())
		root, err := w.auto.repo.GetRoot(w.t.Context(), w.root.ID)
		return err == nil && root.ActiveCount == 0
	})
}

func (w *threadWorkRunnerFixture) expireRegisteredRoot() {
	w.t.Helper()
	// 模拟恢复已有的有界执行；没有执行证明的新有界准入仍必须拒绝。
	_, err := w.pool.Exec(w.t.Context(), `UPDATE collaboration_roots SET budget_mode='hard',max_total_delegations=100,max_continuations=1,max_total_tokens=1,max_total_cost_micros=1,currency='USD',root_ttl_seconds=60,reserve_tokens=1,reserve_cost_micros=1,window_max_roots=1,window_max_delegations=100,window_max_tokens=1,window_max_cost_micros=1,deadline_at=clock_timestamp()-interval '1 second' WHERE id=$1`, w.root.ID)
	if err != nil {
		w.t.Fatal(err)
	}
}

func (w *threadWorkRunnerFixture) assertRawUsage() {
	w.t.Helper()
	value := w.execution()
	var usage []threadUsageFact
	if json.Unmarshal(value.RawUsage, &usage) != nil || len(usage) != 1 || usage[0].InputTokens != 13 || usage[0].ReportedCostUSD == nil {
		w.t.Fatalf("usage=%s", value.RawUsage)
	}
	root, err := w.auto.repo.GetRoot(w.t.Context(), w.root.ID)
	if err != nil || root.SettledTokens != 0 || root.SettledCostMicros != 0 {
		w.t.Fatal("BudgetNone invented a shared ledger", root, err)
	}
}
