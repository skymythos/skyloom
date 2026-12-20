package agentsservice

import (
	"context"
	"encoding/json"
	"errors"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/recoverytest"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/jackc/pgx/v5/pgxpool"
	"testing"
	"time"
)

type recoveryWorker struct {
	fakeWorker
	recover func(context.Context, automation.ExecuteRequest) (automation.Run, error)
}

func (r *recoveryWorker) Recover(ctx context.Context, request automation.ExecuteRequest) (automation.Run, error) {
	return r.recover(ctx, request)
}
func (s *memoryStore) ApplyRecovery(_ context.Context, run automation.Run, expected uint64) error {
	if runGeneration(s.run) == runGeneration(run) {
		return nil
	}
	if runGeneration(s.run) != expected {
		return ErrConflict
	}
	s.run = run
	return nil
}
func recoveryFixture(t *testing.T) (*Service, *memoryStore, *recoveryWorker) {
	t.Helper()
	def := definition()
	def.Revision = 1
	revision, err := automation.Freeze(def, nil)
	if err != nil {
		t.Fatal(err)
	}
	store := &memoryStore{definition: def, revision: revision, run: automation.Run{ID: "automation-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", WorkspaceID: "w", DefinitionID: def.ID, Revision: 1, Digest: revision.Digest, Status: "failed", CreatedBy: "member", RunAs: "member", ExecutionGeneration: 1, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}}
	worker := &recoveryWorker{}
	service := &Service{Gate: fixtureGate(), Agents: fixtureHubAgents{}, Store: store, Workers: worker, Recoveries: recoverytest.New(), Credentials: newFakeCredentials(), Resolve: func(context.Context, iam.Principal, automation.Definition) ([]automation.Capability, error) {
		return nil, nil
	}, Principals: func(_ context.Context, user string) (iam.Principal, error) {
		p := principal(iam.WorkspaceMember)
		p.SubjectID = user
		return p, nil
	}}
	store.run.Models, err = service.bindModels(t.Context(), def)
	if err != nil {
		t.Fatal(err)
	}
	return service, store, worker
}
func TestRecoveryLostReceiptReusesIntentAcrossServiceRestart(t *testing.T) {
	service, store, worker := recoveryFixture(t)
	var requests []automation.ExecuteRequest
	recovered := store.run
	recovered.ExecutionGeneration = 2
	recovered.Status = "running"
	recovered.Sequence = 9
	worker.recover = func(_ context.Context, request automation.ExecuteRequest) (automation.Run, error) {
		requests = append(requests, request)
		if len(requests) == 1 {
			return automation.Run{}, context.DeadlineExceeded
		}
		return recovered, nil
	}
	op, err := service.Recover(t.Context(), principal(iam.WorkspaceMember), "w", store.run.ID, "recover-1", 1)
	if err != nil || op.Status != "pending" || store.run.ExecutionGeneration != 1 {
		t.Fatalf("lost receipt: %#v %v %#v", op, err, store.run)
	}
	if err = service.Cancel(t.Context(), principal(iam.WorkspaceMember), "w", store.run.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("cancel hid pending recovery: %v", err)
	}
	// 重新装配 Service，只有持久仓库和 Worker 回执参与恢复。
	restarted := *service
	restarted.reconcileRecoveries(t.Context())
	op, err = restarted.RecoveryStatus(t.Context(), principal(iam.WorkspaceMember), "w", store.run.ID, "recover-1")
	if err != nil || op.Status != "applied" || store.run.ExecutionGeneration != 2 {
		t.Fatalf("reconcile: %#v %v %#v", op, err, store.run)
	}
	if len(requests) != 2 || requests[0].CommandID != requests[1].CommandID || requests[0].ExpectedGeneration != requests[1].ExpectedGeneration || requests[0].Revision.Digest != requests[1].Revision.Digest {
		t.Fatalf("intent changed: %#v", requests)
	}
	if _, err = restarted.Recover(t.Context(), principal(iam.WorkspaceMember), "w", store.run.ID, "recover-1", 1); err != nil || len(requests) != 2 {
		t.Fatalf("completed command replayed: %v, calls=%d", err, len(requests))
	}
	if _, err = restarted.Recover(t.Context(), principal(iam.WorkspaceMember), "w", store.run.ID, "recover-1", 2); !errors.Is(err, ErrConflict) {
		t.Fatalf("changed body: %v", err)
	}
}
func TestRecoveryRechecksBothIdentitiesAndDoesNotReplayAfterRevocation(t *testing.T) {
	for _, subject := range []string{"operator", "member"} {
		t.Run(subject, func(t *testing.T) {
			service, store, worker := recoveryFixture(t)
			actor := principal(iam.WorkspaceAdmin)
			actor.SubjectID = "operator"
			calls := 0
			service.Principals = func(_ context.Context, id string) (iam.Principal, error) {
				if id == actor.SubjectID {
					return actor, nil
				}
				return principal(iam.WorkspaceMember), nil
			}
			worker.recover = func(context.Context, automation.ExecuteRequest) (automation.Run, error) {
				calls++
				return automation.Run{}, context.DeadlineExceeded
			}
			if _, err := service.Recover(t.Context(), actor, "w", store.run.ID, "revoke", 1); err != nil {
				t.Fatal(err)
			}
			service.Principals = func(_ context.Context, id string) (iam.Principal, error) {
				if id == subject {
					return iam.Principal{}, iam.ErrAuthenticationFailed
				}
				if id == actor.SubjectID {
					return actor, nil
				}
				return principal(iam.WorkspaceMember), nil
			}
			service.reconcileRecoveries(t.Context())
			op, err := service.RecoveryStatus(t.Context(), actor, "w", store.run.ID, "revoke")
			if err != nil || op.Status != "rejected" || op.Failure != "forbidden" || calls != 1 {
				t.Fatalf("revoked identity replay: %#v %v calls=%d", op, err, calls)
			}
		})
	}
}
func TestRecoveryRejectsAnotherMembersExecutionAndStaleWorkerReceipt(t *testing.T) {
	service, store, worker := recoveryFixture(t)
	another := principal(iam.WorkspaceMember)
	another.SubjectID = "another"
	if _, err := service.Recover(t.Context(), another, "w", store.run.ID, "unowned", 1); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	worker.recover = func(context.Context, automation.ExecuteRequest) (automation.Run, error) { return store.run, nil }
	if _, err := service.Recover(t.Context(), principal(iam.WorkspaceMember), "w", store.run.ID, "stale", 1); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale generation accepted: %v", err)
	}
	if store.run.ExecutionGeneration != 1 {
		t.Fatal("stale response changed projection")
	}
}
func TestPostgresRecoveryFencesPriorGenerationAndEmitsDistinctCompletions(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	store := PostgresStore{Pool: pool}
	if err = store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	run := automation.Run{ID: "generation-run", WorkspaceID: "w", CreatedBy: "member", RunAs: "member", Status: "running", ExecutionGeneration: 1, Sequence: 5, CreatedAt: now, UpdatedAt: now}
	run, err = store.CreateRun(t.Context(), run, "create-key", "digest")
	if err != nil {
		t.Fatal(err)
	}
	run.Status = "failed"
	run.Sequence = 6
	if err = store.UpdateRun(t.Context(), run, "running", 1); err != nil {
		t.Fatal(err)
	}
	old := run
	run.ExecutionGeneration = 2
	run.Status = "running"
	run.Sequence = 8
	if err = store.ApplyRecovery(t.Context(), run, 1); err != nil {
		t.Fatal(err)
	}
	old.Status = "succeeded"
	old.Sequence = 1000
	if err = store.UpdateRun(t.Context(), old, "running", 1); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetRun(t.Context(), "w", run.ID)
	if err != nil || got.ExecutionGeneration != 2 || got.Status != "running" {
		t.Fatalf("old generation overwrote: %#v %v", got, err)
	}
	stale := run
	stale.Status = "failed"
	stale.Sequence = 7
	if err = store.UpdateRun(t.Context(), stale, "running", 2); err != nil {
		t.Fatal(err)
	}
	got, _ = store.GetRun(t.Context(), "w", run.ID)
	if got.Sequence != 8 || got.Status != "running" {
		t.Fatal("old sequence overwrote projection")
	}
	run.Status = "succeeded"
	run.Sequence = 9
	for range 2 {
		if err = store.UpdateRun(t.Context(), run, "running", 2); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := pool.Query(t.Context(), `SELECT body FROM cowork_events WHERE body->>'type' IN ('cowork.run.failed','cowork.run.succeeded') ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	events := map[string]bool{}
	for rows.Next() {
		var raw []byte
		var event automation.Event
		if err = rows.Scan(&raw); err != nil {
			t.Fatal(err)
		}
		if err = json.Unmarshal(raw, &event); err != nil {
			t.Fatal(err)
		}
		events[event.ID] = true
	}
	if rows.Err() != nil || len(events) != 2 || !events[run.ID+":failed"] || !events[run.ID+":generation:2:succeeded"] {
		t.Fatalf("completion identities: %#v %v", events, rows.Err())
	}
}
