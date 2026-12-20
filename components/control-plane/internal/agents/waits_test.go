package agentsservice

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/recovery"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/jackc/pgx/v5/pgxpool"
)

// waitWorker 记录恢复请求。next 决定 Recover 返回的节点；Cancel 返回 canceled 且 Failure 为空。
type waitWorker struct {
	fakeWorker
	requests []automation.ExecuteRequest
	next     []automation.NodeResult
	current  func() automation.Run
}

func (r *waitWorker) Recover(_ context.Context, request automation.ExecuteRequest) (automation.Run, error) {
	r.requests = append(r.requests, request)
	run := r.current()
	run.ExecutionGeneration, run.Status, run.Nodes = request.ExpectedGeneration+1, "running", r.next
	return run, nil
}
func (r *waitWorker) Cancel(context.Context, string, string) (automation.Run, error) {
	run := r.current()
	run.Status, run.Failure = "canceled", ""
	return run, nil
}

// waitHarness 是一个已发布的编排和它的一个 Run。A 不需要审批；B 由 approver 审批；
// C 没有指定审批人，由 Run 创建者 member 审批。三个节点并行。
type waitHarness struct {
	t       *testing.T
	pool    *pgxpool.Pool
	store   PostgresStore
	service *Service
	worker  *waitWorker
	runID   string
}

func gatedDefinition() automation.Definition {
	def := definition()
	base := def.Graph.WorkNodes[0]
	a, b, c := base, base, base
	a.ID, b.ID, c.ID = "A", "B", "C"
	b.Approval = &automation.Approval{When: "start", Approvers: []string{"approver"}}
	c.Approval = &automation.Approval{When: "start"}
	def.Graph.WorkNodes = []automation.Node{a, b, c}
	def.Revision = 1
	return def
}

func member(id string, role iam.WorkspaceRole) iam.Principal {
	p := principal(role)
	p.SubjectID = id
	return p
}

func newWaitHarness(t *testing.T) *waitHarness {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	store := PostgresStore{Pool: pool}
	commands := recovery.PostgresStore{Pool: pool}
	if err = store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = commands.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	def := gatedDefinition()
	if _, err = store.SaveDefinition(t.Context(), def, 0); err != nil {
		t.Fatal(err)
	}
	revision, err := automation.Freeze(def, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.Publish(t.Context(), revision); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	run, err := store.CreateRun(t.Context(), automation.Run{Models: fixtureBindings(t, def), ID: "automation-0123456789abcdef0123456789abcdef", WorkspaceID: "w", DefinitionID: def.ID, DefinitionName: def.Name, Revision: 1, Digest: revision.Digest, Status: "running", ExecutionGeneration: 1, Inputs: map[string]any{}, Nodes: []automation.NodeResult{}, CreatedBy: "member", RunAs: "member", CreatedAt: now, UpdatedAt: now}, "key", "digest")
	if err != nil {
		t.Fatal(err)
	}
	h := &waitHarness{t: t, pool: pool, store: store, runID: run.ID}
	h.worker = &waitWorker{current: h.run}
	h.service = &Service{Gate: fixtureGate(), Agents: fixtureHubAgents{}, Store: store, Workers: h.worker, Recoveries: commands, Credentials: newFakeCredentials(), Resolve: func(context.Context, iam.Principal, automation.Definition) ([]automation.Capability, error) {
		return nil, nil
	}, Principals: func(_ context.Context, id string) (iam.Principal, error) {
		return member(id, iam.WorkspaceMember), nil
	}}
	return h
}

func (h *waitHarness) run() automation.Run {
	h.t.Helper()
	run, err := h.store.GetRun(context.Background(), "w", h.runID)
	if err != nil {
		h.t.Fatal(err)
	}
	return run
}

// observe 写入一次 Worker 观察，规则与 Worker 相同。
func (h *waitHarness) observe(status string, nodes ...automation.NodeResult) {
	h.t.Helper()
	current := h.run()
	next := current
	next.Status, next.Nodes, next.Sequence = status, nodes, current.Sequence+1
	if err := h.store.UpdateRun(h.t.Context(), next, current.Status, runGeneration(current)); err != nil {
		h.t.Fatal(err)
	}
}

func (h *waitHarness) commands() map[string]string {
	h.t.Helper()
	rows, err := h.pool.Query(h.t.Context(), `SELECT command_id,status FROM execution_recovery_commands WHERE run_id=$1`, h.runID)
	if err != nil {
		h.t.Fatal(err)
	}
	defer rows.Close()
	result := map[string]string{}
	for rows.Next() {
		var id, status string
		if err = rows.Scan(&id, &status); err != nil {
			h.t.Fatal(err)
		}
		result[id] = status
	}
	return result
}

// waits 返回 Run 的全部等待项：节点 ID 到状态。
func (h *waitHarness) waits() map[string]string {
	h.t.Helper()
	rows, err := h.pool.Query(h.t.Context(), `SELECT node_id,status FROM cowork_waits WHERE run_id=$1`, h.runID)
	if err != nil {
		h.t.Fatal(err)
	}
	defer rows.Close()
	result := map[string]string{}
	for rows.Next() {
		var id, status string
		if err = rows.Scan(&id, &status); err != nil {
			h.t.Fatal(err)
		}
		result[id] = status
	}
	return result
}

func node(id, status string) automation.NodeResult {
	return automation.NodeResult{ID: id, Status: status}
}

func approver() iam.Principal { return member("approver", iam.WorkspaceMember) }
func creator() iam.Principal  { return member("member", iam.WorkspaceMember) }

func TestRemovedApprovalCreatesNoWaitsOrCommands(t *testing.T) {
	h := newWaitHarness(t)
	h.observe("waiting", node("A", "succeeded"), node("B", "waiting"))
	h.observe("waiting", node("A", "succeeded"), node("B", "waiting"))
	if len(h.waits()) != 0 || len(h.commands()) != 1 {
		t.Fatal("approval was recreated")
	}
	if _, err := h.pool.Exec(t.Context(), `INSERT INTO cowork_waits(workspace_id,run_id,node_id,approvers) VALUES('w',$1,'B','["approver"]')`, h.runID); err != nil {
		t.Fatal(err)
	}
	if waits, err := h.service.ListWaits(t.Context(), approver(), "w"); err != nil || len(waits) != 0 {
		t.Fatal(waits, err)
	}
	for _, decision := range []string{DecisionApprove, DecisionReject} {
		if _, err := h.service.ResolveWait(t.Context(), creator(), "w", waitID(h.runID, "B"), decision); !errors.Is(err, ErrNotFound) {
			t.Fatal(err)
		}
	}
	if _, err := h.pool.Exec(t.Context(), `DELETE FROM execution_recovery_commands`); err != nil {
		t.Fatal(err)
	}
	if err := h.store.QueueLegacyWaits(t.Context()); err != nil {
		t.Fatal(err)
	}
	if h.waits()["B"] != WaitClosed {
		t.Fatal(h.waits())
	}
	if len(h.commands()) != 1 {
		t.Fatal(h.commands())
	}
}

func TestRemovedApprovalCannotGrantRecoveryRights(t *testing.T) {
	h := newWaitHarness(t)
	h.observe("waiting", node("B", "waiting"))
	if _, err := h.pool.Exec(t.Context(), `INSERT INTO cowork_waits(workspace_id,run_id,node_id,approvers,status,decided_by) VALUES('w',$1,'B','["approver"]','approved','approver')`, h.runID); err != nil {
		t.Fatal(err)
	}
	payload := []byte(`{"generation":1,"approval":true}`)
	command := recovery.Command{Key: recovery.Key{WorkspaceID: "w", Kind: agentsRecoveryKind, RunID: h.runID, CommandID: "approval:legacy"}, ActorID: "approver", ExpectedGeneration: 1, Payload: payload}
	if _, err := h.service.recoveryTarget(t.Context(), command); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	command.ActorID = "member"
	if _, err := h.service.recoveryTarget(t.Context(), command); err != nil {
		t.Fatal(err)
	}
	if _, err := h.service.ListWaits(t.Context(), iam.Principal{}, "w"); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	if _, err := h.service.ResolveWait(t.Context(), iam.Principal{}, "w", "x", DecisionApprove); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
}

func TestPostgresWaitingRunDoesNotBlockTriggersOrPolling(t *testing.T) {
	q := eventQueueFixture(t)
	now := time.Now().UTC()
	waiting, err := q.Store.CreateRun(t.Context(), automation.Run{ID: "automation-parked", WorkspaceID: "w", DefinitionID: "first", Revision: 1, Status: "running", ExecutionGeneration: 1, Inputs: map[string]any{}, Nodes: []automation.NodeResult{}, CreatedBy: "member", RunAs: "member", CreatedAt: now, UpdatedAt: now}, "parked", "digest")
	if err != nil {
		t.Fatal(err)
	}
	waiting.Status, waiting.Sequence = automation.StatusWaiting, 1
	if err = q.Store.UpdateRun(t.Context(), waiting, "running", 1); err != nil {
		t.Fatal(err)
	}
	subscribe(t, q, "a", "external", "request", "first")
	acceptExternal(t, q, "while-waiting")
	if _, err = q.ConsumeOne(t.Context()); err != nil {
		t.Fatal(err)
	}
	if routes := externalRoutes(t, q, "while-waiting"); len(routes) != 1 || routes[0].Status != "admitted" {
		t.Fatalf("routes = %#v", routes)
	}
	pending, err := q.Store.PendingRuns(t.Context())
	if err != nil || slices.ContainsFunc(pending, func(r automation.Run) bool { return r.ID == waiting.ID }) || len(pending) != 1 {
		t.Fatalf("pending = %#v, %v", pending, err)
	}
	dashboard, err := q.Store.Dashboard(t.Context(), "w", now.Add(-time.Hour), now.Add(time.Hour))
	if err != nil || dashboard.ActiveRuns != 2 {
		t.Fatalf("dashboard = %#v, %v", dashboard, err)
	}
}

func TestMergeObservationKeepsTheCancelReason(t *testing.T) {
	for _, tc := range []struct{ status, observed, want string }{
		{"canceling", "", FailureApprovalRejected},
		{"canceling", "worker failure", "worker failure"},
		{"running", "", ""},
	} {
		run := automation.Run{Status: tc.status, Failure: FailureApprovalRejected}
		mergeObservation(&run, automation.Run{Status: "canceled", Failure: tc.observed})
		if run.Failure != tc.want {
			t.Fatalf("%s/%q: failure = %q", tc.status, tc.observed, run.Failure)
		}
	}
	if err := verifyObservation(automation.Run{Status: "canceling"}, automation.Run{Status: automation.StatusWaiting}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("waiting overwrote canceling: %v", err)
	}
}

func TestPostgresUpgradeQueuesLegacyWaitsOnce(t *testing.T) {
	h := newWaitHarness(t)
	h.observe("waiting", node("B", "waiting"))
	if _, err := h.pool.Exec(t.Context(), `DELETE FROM execution_recovery_commands`); err != nil {
		t.Fatal(err)
	}
	if _, err := h.pool.Exec(t.Context(), `INSERT INTO cowork_waits(workspace_id,run_id,node_id,approvers) VALUES('w',$1,'B','["approver"]')`, h.runID); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := h.store.QueueLegacyWaits(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if len(h.commands()) != 1 || h.waits()["B"] != WaitClosed {
		t.Fatal(h.commands(), h.waits())
	}
	var actor string
	if err := h.pool.QueryRow(t.Context(), `SELECT actor_id FROM execution_recovery_commands`).Scan(&actor); err != nil || actor != "member" {
		t.Fatal(actor, err)
	}
}

func TestPostgresLegacyWaitingRunResumesWithoutApproval(t *testing.T) {
	h := newWaitHarness(t)
	h.observe("waiting", node("A", "succeeded"), node("B", "waiting"))
	h.worker.next = []automation.NodeResult{node("A", "succeeded"), node("B", "running")}
	h.service.reconcileRecoveries(t.Context())
	if len(h.worker.requests) != 1 || len(h.worker.requests[0].Approved) != 0 || h.run().Status != "running" {
		t.Fatalf("requests=%+v run=%+v", h.worker.requests, h.run())
	}
	h.service.reconcileRecoveries(t.Context())
	if len(h.worker.requests) != 1 {
		t.Fatal("recovery repeated")
	}
}

func TestPostgresLegacyResumeStorageFailureDoesNotQueue(t *testing.T) {
	for _, broken := range []string{"closed", "commands", "waits", "body"} {
		t.Run(broken, func(t *testing.T) {
			h := newWaitHarness(t)
			h.observe("waiting", node("B", "waiting"))
			if _, err := h.pool.Exec(t.Context(), `DELETE FROM execution_recovery_commands`); err != nil {
				t.Fatal(err)
			}
			var err error
			switch broken {
			case "closed":
				h.pool.Close()
			case "commands":
				_, err = h.pool.Exec(t.Context(), `DROP TABLE execution_recovery_commands`)
			case "waits":
				_, err = h.pool.Exec(t.Context(), `DROP TABLE cowork_waits`)
			case "body":
				_, err = h.pool.Exec(t.Context(), `UPDATE cowork_dag_runs SET body='1'::jsonb WHERE id=$1`, h.runID)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := h.store.QueueLegacyWaits(t.Context()); err == nil {
				t.Fatal("storage failure was hidden")
			}
			if broken == "waits" && len(h.commands()) != 0 {
				t.Fatal("failed transaction queued recovery")
			}
		})
	}
}
