package application

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestRunnerDispatchRegistrationRealPostgresReplayAndTampering(t *testing.T) {
	w := newDispatchRunnerWire(t)
	pool := runnerDispatchTestDatabase(t, w)
	ctx := iam.WithPrincipal(t.Context(), w.runner.owner)
	authority := selectRunnerDispatchTestScope(t, w)
	if authority == nil {
		t.Fatal("runner authority missing")
	}
	detail, err := w.runner.app.GetConversation(ctx, w.runner.owner, "workspace", w.parent.ID)
	if err != nil || len(detail.Turns) != 1 {
		t.Fatalf("source: %v", err)
	}
	source := detail.Turns[0].ID
	q := w.request("frozen-registration")
	input, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	first, err := w.runner.app.PrepareRunnerDispatchRegistration(ctx, w.runner.owner, *authority, source, input)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := w.runner.app.PrepareRunnerDispatchRegistration(ctx, w.runner.owner, *authority, source, input)
	if err != nil || replay.Operation.ID != first.Operation.ID || replay.Operation.RequestSHA256 != first.Operation.RequestSHA256 || replay.SourceMessageID != first.SourceMessageID {
		t.Fatalf("replay changed frozen record: %+v %v", replay, err)
	}
	q.Objective = "changed objective"
	changed, _ := json.Marshal(q)
	if _, err = w.runner.app.PrepareRunnerDispatchRegistration(ctx, w.runner.owner, *authority, source, changed); !errors.Is(err, workspaceagent.ErrIdempotencyConflict) {
		t.Fatalf("changed input: %v", err)
	}
	bad := *authority
	bad.Epoch++
	if _, err = w.runner.app.PrepareRunnerDispatchRegistration(ctx, w.runner.owner, bad, source, input); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("foreign epoch: %v", err)
	}
	assertRunnerRegistrationTampering(t, w, first)
	var count int
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM workspace_agent_runner_dispatch_registrations WHERE operation_id=$1`, first.Operation.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("registrations: %d %v", count, err)
	}
}

func assertRunnerRegistrationTampering(t *testing.T, w *dispatchRunnerWire, original api.ProjectDispatchRecord) {
	t.Helper()
	for name, mutate := range map[string]func(*api.ProjectDispatchRecord){
		"source":     func(r *api.ProjectDispatchRecord) { r.SourceTurn = "foreign-source" },
		"message":    func(r *api.ProjectDispatchRecord) { r.SourceMessageID = "foreign-message" },
		"target":     func(r *api.ProjectDispatchRecord) { r.Target = json.RawMessage(`{"OwnerID":"foreign"}`) },
		"submit key": func(r *api.ProjectDispatchRecord) { r.SubmitKey = "foreign-submit" },
	} {
		t.Run(name, func(t *testing.T) {
			record := original
			mutate(&record)
			valid, err := w.runner.app.RunnerDispatchRegistrationValid(t.Context(), w.runner.owner, record)
			if err != nil || valid {
				t.Fatalf("tampered registration accepted: %v", err)
			}
		})
	}
}

func TestRunnerDispatchPostgresAuthorityPollingIsBoundedAndFair(t *testing.T) {
	w := newDispatchRunnerWire(t)
	pool := runnerDispatchTestDatabase(t, w)
	for i := range 20 {
		authority := native.ProjectDispatchAuthority{OrganizationID: "org", UserID: "owner", WorkspaceID: "workspace", ProjectID: fmt.Sprintf("project-%02d", i), ParentConversationID: fmt.Sprintf("parent-%02d", i), Epoch: 1}
		raw, err := json.Marshal(authority)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = pool.Exec(t.Context(), `INSERT INTO workspace_agent_project_dispatch_authorities(scope_key,owner,document) VALUES($1,'runner',$2)`, fmt.Sprintf("scope-%02d", i), raw); err != nil {
			t.Fatal(err)
		}
	}
	seen := map[string]bool{}
	for range 2 {
		values, err := w.runner.app.RunnerDispatchAuthorities(t.Context())
		if err != nil || len(values) != 16 {
			t.Fatalf("bounded page: %d %v", len(values), err)
		}
		for _, value := range values {
			seen[value.ParentConversationID] = true
		}
	}
	if len(seen) != 20 {
		t.Fatalf("polling starved scopes: %d", len(seen))
	}
}

func TestRunnerDispatchBrokerContinuesAfterOtherScopeLosesPrincipal(t *testing.T) {
	w := newDispatchRunnerWire(t)
	pool := runnerDispatchTestDatabase(t, w)
	authority := selectRunnerDispatchTestScope(t, w)
	if authority == nil {
		t.Fatal("runner authority missing")
	}
	q := w.request("broker-healthy")
	var operation workspaceagent.ProjectThreadDispatchOperation
	w.call("POST", "project-thread-dispatch", q, 200, &operation)
	deadline := time.NewTimer(8 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		record := readBrokerTestRecord(t, w, *authority, q)
		if record.PreparationKind == "thread" {
			break
		}
		select {
		case <-deadline.C:
			t.Fatalf("thread preparation not queued: %+v", record)
		case <-ticker.C:
		}
	}
	foreign := *authority
	foreign.UserID, foreign.ProjectID, foreign.ParentConversationID = "revoked-user", "foreign-project", "foreign-parent"
	raw, _ := json.Marshal(foreign)
	if _, err := pool.Exec(t.Context(), `INSERT INTO workspace_agent_project_dispatch_authorities(scope_key,owner,document) VALUES('revoked-scope','runner',$1)`, raw); err != nil {
		t.Fatal(err)
	}
	err := reconcileRunnerDispatchPreparations(t.Context(), w.runner.app)
	if !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("revoked scope: %v", err)
	}
	record := readBrokerTestRecord(t, w, *authority, q)
	if record.Fence == 0 || record.PreparationKind != "" || !record.AuthorizedUntil.After(time.Now()) {
		t.Fatalf("healthy scope was not prepared: %+v", record)
	}
}

func readBrokerTestRecord(t *testing.T, w *dispatchRunnerWire, authority native.ProjectDispatchAuthority, q workspaceagent.ProjectThreadDispatchRequest) api.ProjectDispatchRecord {
	t.Helper()
	raw, err := w.runner.app.CallRunnerProjectDispatch(t.Context(), w.runner.owner, api.DispatchGet, api.ProjectDispatchCommand{Authority: authority, WorkItemID: q.WorkItemID, OperationRevision: q.OperationRevision})
	var record api.ProjectDispatchRecord
	if err != nil || json.Unmarshal(raw, &record) != nil {
		t.Fatalf("read dispatch: %v", err)
	}
	return record
}
