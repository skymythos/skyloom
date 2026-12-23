package application

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceschema "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/schema/workspace"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestRunnerDispatchRealPostgresAndRunner(t *testing.T) {
	w := newDispatchRunnerWire(t)
	pool := runnerDispatchTestDatabase(t, w)
	ctx := iam.WithPrincipal(t.Context(), w.runner.owner)
	authority := selectRunnerDispatchTestScope(t, w)
	if authority == nil {
		t.Fatal("new scope did not select Runner")
	}
	q := w.request("runner-research")
	op, err := w.runner.app.DispatchProjectThread(ctx, w.runner.owner, q)
	if err != nil {
		t.Fatalf("register after completed source: %v", err)
	}
	assertRunnerDispatchNewLedger(t, w, pool, *authority, q, op)
	if err = w.runner.app.ReconcileProjectDispatches(ctx); err != nil && !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("legacy reconciler: %v", err)
	}
	assertRunnerDispatchViews(t, w, q, op)
	settled := driveRunnerDispatch(t, w, *authority, q)
	if settled.TurnID == "" || settled.ThreadID == "" {
		t.Fatalf("incomplete settlement: %+v", settled)
	}
	assertRunnerDispatchDependency(t, w, *authority, settled)
	assertRunnerDispatchApproval(t, w, *authority)
	assertRunnerDispatchReuseExistingThread(t, w, *authority, settled)
}

func assertRunnerDispatchRecall(t *testing.T, w *dispatchRunnerWire, operation workspaceagent.ProjectThreadDispatchOperation) {
	t.Helper()
	ctx := iam.WithPrincipal(t.Context(), w.runner.owner)
	detail, err := w.runner.app.GetConversation(ctx, w.runner.owner, "workspace", w.parent.ID)
	if err != nil || len(detail.Turns) != 1 {
		t.Fatalf("source turn: %v", err)
	}
	source := detail.Turns[0]
	tools, _, err := w.runner.app.ResolveProjectTools(ctx, w.runner.owner, source)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools {
		if tool.Definition().ProviderName() != "project_work_recall__v1" {
			continue
		}
		args, _ := json.Marshal(map[string]any{"threadId": operation.ThreadID, "readSource": true})
		raw, err := tool.Execute(ctx, agentruntime.RuntimeToolCall{Name: "project_work_recall__v1", TurnID: source.ID, WorkspaceID: source.WorkspaceID, Arguments: args})
		if err != nil {
			t.Fatalf("recall tool: %v", err)
		}
		var result struct {
			Source struct {
				Origin, TurnID string
				Messages       []struct{ ID string }
			}
		}
		if json.Unmarshal(raw, &result) != nil || result.Source.Origin != "dispatch" || result.Source.TurnID != source.ID {
			t.Fatalf("recall origin: %s", raw)
		}
		for _, message := range result.Source.Messages {
			if message.ID == source.MessageID {
				return
			}
		}
		t.Fatalf("recall missing frozen source message %s: %s", source.MessageID, raw)
	}
	t.Fatal("recall tool missing")
}

func assertRunnerDispatchDependency(t *testing.T, w *dispatchRunnerWire, authority native.ProjectDispatchAuthority, upstream workspaceagent.ProjectThreadDispatchOperation) {
	t.Helper()
	q := w.request("runner-dependent")
	q.Dependencies = []api.WorkItemDependency{{WorkItemID: upstream.WorkItemID, OperationRevision: upstream.OperationRevision, RequirementsRevision: 1, Condition: "delivery_accepted"}}
	var pending workspaceagent.ProjectThreadDispatchOperation
	w.call("POST", "project-thread-dispatch", q, 200, &pending)
	deadline := time.NewTimer(1500 * time.Millisecond)
	defer deadline.Stop()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
waitEarlyAdmission:
	for {
		if err := w.runner.app.ReconcileRunnerDispatchPreparation(t.Context(), authority); err != nil && !errors.Is(err, workspaceagent.ErrNotFound) {
			t.Fatal(err)
		}
		current := w.operation(q)
		if current.TurnID != "" || current.Phase == "submitting" || current.Phase == "accepted" {
			t.Fatalf("dependency admitted early: %+v", current)
		}
		select {
		case <-deadline.C:
			break waitEarlyAdmission
		case <-ticker.C:
		}
	}
	w.assertDeliveryAndReview(upstream)
	settled := driveRunnerDispatch(t, w, authority, q)
	if settled.TurnID == "" {
		t.Fatalf("accepted dependency did not run: %+v", settled)
	}
}

func assertRunnerDispatchApproval(t *testing.T, w *dispatchRunnerWire, authority native.ProjectDispatchAuthority) {
	t.Helper()
	w.call("POST", "action-mode-update", map[string]any{"workspaceId": "workspace", "conversationId": w.parent.ID, "scope": "conversation", "mode": "confirm_each", "expectedRevision": w.parent.ActionModeRevision}, 200, nil)
	q := w.request("runner-approved")
	var pending workspaceagent.ProjectThreadDispatchOperation
	w.call("POST", "project-thread-dispatch", q, 200, &pending)
	if pending.Phase != "awaiting_approval" {
		t.Fatalf("expected approval: %+v", pending)
	}
	if err := w.runner.app.ReconcileRunnerDispatchPreparation(t.Context(), authority); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("unapproved preparation: %v", err)
	}
	decision := workspaceagent.ProjectThreadDispatchDecision{WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, ParentConversationID: q.ParentConversationID, WorkItemID: q.WorkItemID, OperationRevision: q.OperationRevision, ExpectedRevision: pending.Revision, RequestSHA256: pending.RequestSHA256, Decision: "approve"}
	w.call("POST", "project-thread-dispatch-decision", decision, 200, nil)
	settled := driveRunnerDispatch(t, w, authority, q)
	if settled.ThreadID == "" || settled.TurnID == "" {
		t.Fatalf("approved execution: %+v", settled)
	}
}

func assertRunnerDispatchViews(t *testing.T, w *dispatchRunnerWire, q workspaceagent.ProjectThreadDispatchRequest, operation workspaceagent.ProjectThreadDispatchOperation) {
	t.Helper()
	ctx := iam.WithPrincipal(t.Context(), w.runner.owner)
	sources, err := w.runner.app.ListPendingProjectThreadDispatchSources(ctx, w.runner.owner, q.WorkspaceID, q.ProjectID, q.ParentConversationID)
	if err != nil || len(sources) != 1 || sources[0].OperationID != operation.ID || sources[0].SourceTurnID == "" {
		t.Fatalf("pending sources: %+v %v", sources, err)
	}
	items, err := w.runner.app.ListProjectWorkItems(ctx, w.runner.owner, q.WorkspaceID, q.ProjectID, q.ParentConversationID)
	if err != nil || len(items) != 1 || items[0].OperationID != operation.ID {
		t.Fatalf("work items: %+v %v", items, err)
	}
	request := workspaceagent.ProjectWorkbenchRequest{WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, ParentConversationID: q.ParentConversationID}
	snapshot, err := w.runner.app.GetProjectWorkbench(ctx, w.runner.owner, request)
	if err != nil || len(snapshot.WorkItems) != 1 || snapshot.WorkItems[0].OperationID != operation.ID {
		t.Fatalf("workbench: %+v %v", snapshot, err)
	}
}

func TestRunnerDispatchLegacyScopeRemainsPostgres(t *testing.T) {
	w := newDispatchRunnerWire(t)
	pool := runnerDispatchTestDatabase(t, w)
	ctx := iam.WithPrincipal(t.Context(), w.runner.owner)
	q := w.request("legacy-research")
	op, err := w.runner.app.DispatchProjectThread(ctx, w.runner.owner, q)
	if err != nil {
		t.Fatal(err)
	}
	if authority := selectRunnerDispatchTestScope(t, w); authority != nil {
		t.Fatalf("legacy scope switched: %+v", authority)
	}
	var count int
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM workspace_agent_project_dispatches WHERE id=$1`, op.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("legacy record: %d %v", count, err)
	}
}

func TestRunnerDispatchConcurrentApprovalCAS(t *testing.T) {
	w := newDispatchRunnerWire(t)
	pool := runnerDispatchTestDatabase(t, w)
	authority := selectRunnerDispatchTestScope(t, w)
	if authority == nil {
		t.Fatal("new scope did not select Runner")
	}
	w.call("POST", "action-mode-update", map[string]any{"workspaceId": "workspace", "conversationId": w.parent.ID, "scope": "conversation", "mode": "confirm_each", "expectedRevision": w.parent.ActionModeRevision}, 200, nil)
	q := w.request("concurrent-decision")
	var pending workspaceagent.ProjectThreadDispatchOperation
	w.call("POST", "project-thread-dispatch", q, 200, &pending)
	if pending.Phase != "awaiting_approval" {
		t.Fatalf("expected approval: %+v", pending)
	}
	decision := workspaceagent.ProjectThreadDispatchDecision{WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, ParentConversationID: q.ParentConversationID, WorkItemID: q.WorkItemID, OperationRevision: q.OperationRevision, ExpectedRevision: pending.Revision, RequestSHA256: pending.RequestSHA256}
	winner := runConcurrentDispatchDecisions(t, w, decision)
	t.Logf("concurrent decision winner: %s", winner)
	assertAppliedDispatchDecision(t, pool, pending.ID, winner)
	assertConcurrentDispatchOutcome(t, w, *authority, q, winner)
}

func runConcurrentDispatchDecisions(t *testing.T, w *dispatchRunnerWire, base workspaceagent.ProjectThreadDispatchDecision) string {
	t.Helper()
	type outcome struct {
		decision string
		err      error
	}
	start := make(chan struct{})
	results := make(chan outcome, 2)
	for _, name := range []string{"approve", "reject"} {
		go func(name string) {
			<-start
			q := base
			q.Decision, q.RequestID = name, "concurrent-"+name
			_, err := w.runner.app.DecideProjectThreadDispatch(t.Context(), w.runner.owner, q)
			results <- outcome{name, err}
		}(name)
	}
	close(start)
	winner, conflicts := "", 0
	for range 2 {
		value := <-results
		if value.err == nil {
			winner = value.decision
			continue
		}
		if !errors.Is(value.err, workspaceagent.ErrConflict) {
			t.Fatalf("decision %s: %v", value.decision, value.err)
		}
		conflicts++
	}
	if winner == "" || conflicts != 1 {
		t.Fatalf("winner %q conflicts %d", winner, conflicts)
	}
	return winner
}

func assertAppliedDispatchDecision(t *testing.T, pool *pgxpool.Pool, operationID, winner string) {
	t.Helper()
	var applied int
	var decision string
	err := pool.QueryRow(t.Context(), `SELECT count(*),COALESCE(max(decision),'') FROM workspace_agent_runner_dispatch_decisions WHERE operation_id=$1 AND applied`, operationID).Scan(&applied, &decision)
	if err != nil || applied != 1 || decision != winner {
		t.Fatalf("applied receipt %d %q, winner %q: %v", applied, decision, winner, err)
	}
}

func assertConcurrentDispatchOutcome(t *testing.T, w *dispatchRunnerWire, authority native.ProjectDispatchAuthority, q workspaceagent.ProjectThreadDispatchRequest, winner string) {
	t.Helper()
	raw, err := w.runner.app.CallRunnerProjectDispatch(t.Context(), w.runner.owner, api.DispatchGet, api.ProjectDispatchCommand{Authority: authority, WorkItemID: q.WorkItemID, OperationRevision: q.OperationRevision})
	var record api.ProjectDispatchRecord
	if err != nil || json.Unmarshal(raw, &record) != nil {
		t.Fatalf("record: %v", err)
	}
	approved, err := w.runner.app.RunnerDispatchApproved(t.Context(), w.runner.owner, record)
	if err != nil || approved != (winner == "approve") {
		t.Fatalf("approval %v winner %s: %v", approved, winner, err)
	}
	if approved {
		settled := driveRunnerDispatch(t, w, authority, q)
		if settled.TurnID == "" {
			t.Fatal("approved dispatch was not accepted")
		}
		return
	}
	time.Sleep(1200 * time.Millisecond)
	current := w.operation(q)
	if current.TurnID != "" || current.Phase != "rejected" {
		t.Fatalf("rejected dispatch executed: %+v", current)
	}
}

func selectRunnerDispatchTestScope(t *testing.T, w *dispatchRunnerWire) *native.ProjectDispatchAuthority {
	t.Helper()
	ctx := iam.WithPrincipal(t.Context(), w.runner.owner)
	detail, err := w.runner.app.GetConversation(ctx, w.runner.owner, "workspace", w.parent.ID)
	if err != nil || len(detail.Turns) != 1 {
		t.Fatalf("source: %+v %v", detail, err)
	}
	var accepted api.Accept
	data, err := json.Marshal(detail.Conversation)
	if err != nil || json.Unmarshal(data, &accepted.Conversation) != nil {
		t.Fatal("convert parent")
	}
	data, err = json.Marshal(detail.Turns[0])
	if err != nil || json.Unmarshal(data, &accepted.Turn) != nil {
		t.Fatal("convert source")
	}
	run := native.RunRequest{WorkspaceID: "workspace", ConversationID: w.parent.ID, TurnID: detail.Turns[0].ID}
	authority, err := w.runner.app.PrepareRunnerDispatchScope(ctx, w.runner.owner, run, accepted)
	if err != nil {
		t.Fatalf("scope: %+v %v", authority, err)
	}
	return authority
}

func runnerDispatchTestDatabase(t *testing.T, w *dispatchRunnerWire) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err = iam.NewPostgresRepository(pool).Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = workspaceschema.Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	repo, err := workspaceagent.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = repo.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = w.runner.app.SetProjectDispatch(repo, w.runner.identities); err != nil {
		t.Fatal(err)
	}
	return pool
}

func assertRunnerDispatchNewLedger(t *testing.T, w *dispatchRunnerWire, pool *pgxpool.Pool, authority native.ProjectDispatchAuthority, q workspaceagent.ProjectThreadDispatchRequest, op workspaceagent.ProjectThreadDispatchOperation) {
	t.Helper()
	var count int
	err := pool.QueryRow(t.Context(), `SELECT count(*) FROM workspace_agent_project_dispatches WHERE id=$1`, op.ID).Scan(&count)
	if err != nil || count != 0 {
		t.Fatalf("legacy ledger: %d %v", count, err)
	}
	assertRunnerDispatchLegacyInsertFenced(t, pool, op)
	got := w.operation(q)
	if got.ID != op.ID {
		t.Fatalf("runner ledger: %+v", got)
	}
	raw, err := w.runner.app.CallRunnerProjectDispatch(t.Context(), w.runner.owner, api.DispatchGet, api.ProjectDispatchCommand{Authority: authority, WorkItemID: q.WorkItemID, OperationRevision: q.OperationRevision})
	var record api.ProjectDispatchRecord
	if err != nil || json.Unmarshal(raw, &record) != nil {
		t.Fatalf("runner record: %v", err)
	}
	valid, err := w.runner.app.RunnerDispatchRegistrationValid(t.Context(), w.runner.owner, record)
	if err == nil && valid {
		return
	}
	var stored []byte
	_ = pool.QueryRow(t.Context(), `SELECT document FROM workspace_agent_runner_dispatch_registrations WHERE operation_id=$1`, op.ID).Scan(&stored)
	t.Fatalf("registration receipt mismatch: %v; stored=%s; runner=%s", err, stored, raw)
}

func assertRunnerDispatchLegacyInsertFenced(t *testing.T, pool *pgxpool.Pool, op workspaceagent.ProjectThreadDispatchOperation) {
	t.Helper()
	doc, err := json.Marshal(map[string]any{"operation": op})
	if err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(t.Context(), `INSERT INTO workspace_agent_project_dispatches(id,work_key,request_sha256,revision,document,phase,available_at) VALUES($1,$2,$3,1,$4,'pending_capacity',now())`, "old-late-operation", "old-late-work", "old-digest", doc)
	var pgerr *pgconn.PgError
	if !errors.As(err, &pgerr) || pgerr.Code != "23514" {
		t.Fatalf("old binary write was not fenced: %v", err)
	}
	var count int
	if err = pool.QueryRow(t.Context(), `SELECT count(*) FROM workspace_agent_project_dispatches`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("legacy ledger changed: %d %v", count, err)
	}
}

func driveRunnerDispatch(t *testing.T, w *dispatchRunnerWire, authority api.ProjectDispatchAuthority, q workspaceagent.ProjectThreadDispatchRequest) workspaceagent.ProjectThreadDispatchOperation {
	t.Helper()
	deadline := time.NewTimer(25 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	recalled := false
	for {
		op := w.operation(q)
		if q.WorkItemID == "runner-research" && q.OperationRevision == 1 && op.Phase == "submitting" && !recalled {
			assertRunnerDispatchRecall(t, w, op)
			recalled = true
		}
		err := w.runner.app.ReconcileRunnerDispatchPreparation(t.Context(), authority)
		if err != nil && !errors.Is(err, workspaceagent.ErrNotFound) {
			t.Fatalf("preparation: %v", err)
		}
		op = w.operation(q)
		if op.Phase == "settled" {
			if q.WorkItemID == "runner-research" && q.OperationRevision == 1 && !recalled {
				t.Fatal("dispatch source was not recalled before admission")
			}
			return op
		}
		if op.Phase == "blocked" {
			t.Fatalf("blocked: %+v", op)
		}
		select {
		case <-deadline.C:
			t.Fatalf("dispatch did not settle: %+v", w.operation(q))
			return workspaceagent.ProjectThreadDispatchOperation{}
		case <-ticker.C:
		}
	}
}

func assertRunnerDispatchReuseExistingThread(t *testing.T, w *dispatchRunnerWire, authority api.ProjectDispatchAuthority, settled workspaceagent.ProjectThreadDispatchOperation) {
	t.Helper()
	next := w.request("runner-research")
	next.OperationRevision = 2
	next.ExpectedRevision = settled.Revision
	next.ExistingThreadID = settled.ThreadID
	next.Objective = "补充全面只读审查"
	var pending workspaceagent.ProjectThreadDispatchOperation
	w.call("POST", "project-thread-dispatch", next, 200, &pending)
	if pending.Phase == "awaiting_approval" {
		decision := workspaceagent.ProjectThreadDispatchDecision{WorkspaceID: next.WorkspaceID, ProjectID: next.ProjectID, ParentConversationID: next.ParentConversationID, WorkItemID: next.WorkItemID, OperationRevision: next.OperationRevision, ExpectedRevision: pending.Revision, RequestSHA256: pending.RequestSHA256, Decision: "approve"}
		w.call("POST", "project-thread-dispatch-decision", decision, 200, nil)
	}
	reused := driveRunnerDispatch(t, w, authority, next)
	if reused.ThreadID != settled.ThreadID || reused.ExecutionGeneration != 2 || reused.TurnID == "" || reused.TurnID == settled.TurnID {
		t.Fatalf("existing thread reuse = %+v (prior=%+v)", reused, settled)
	}
}
