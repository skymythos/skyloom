package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	environment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestProjectWorkbenchPostgresConcurrentClaimsSkipLocked(t *testing.T) {
	r, pool, workspace, user := newPostgresFixture(t, "workbench-claim-concurrent")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	otherPool, err := pgxpool.NewWithConfig(ctx, pool.Config())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(otherPool.Close)
	other, err := workspaceagent.NewPostgresRepository(otherPool)
	if err != nil {
		t.Fatal(err)
	}
	oldest := testWorkbenchTarget(workspace, user)
	registerClaimTarget(t, r, oldest)
	for i := range 7 {
		q := workspaceagent.ProjectWorkbenchRequest{WorkspaceID: workspace, ProjectID: fmt.Sprintf("project-%d", i), ParentConversationID: "main"}
		registerClaimTarget(t, r, workspaceagent.MakeWorkbenchTarget(user, "org", q, "machine", 1, environment.RuntimeConstraint{}))
	}
	if _, err = pool.Exec(ctx, `UPDATE workspace_agent_project_workbenches SET refreshed_at='1969-01-01' WHERE id=$1`, oldest.ID); err != nil {
		t.Fatal(err)
	}
	lock, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Rollback(ctx) }()
	if _, err = lock.Exec(ctx, `SELECT id FROM workspace_agent_project_workbenches WHERE id=$1 FOR UPDATE`, oldest.ID); err != nil {
		t.Fatal(err)
	}
	type result struct {
		record workspaceagent.WorkbenchRecord
		err    error
	}
	start := make(chan struct{})
	results := make(chan result, 8)
	for _, replica := range []*workspaceagent.PostgresRepository{r, other} {
		for range 4 {
			go func() {
				<-start
				record, err := replica.ClaimWorkbench(ctx)
				results <- result{record, err}
			}()
		}
	}
	close(start)
	claimed := map[string]workspaceagent.WorkbenchRecord{}
	for range 8 {
		got := <-results
		if errors.Is(got.err, workspaceagent.ErrNotFound) {
			continue
		}
		if got.err != nil || got.record.Target.ID == oldest.ID || claimed[got.record.Target.ID].Target.ID != "" {
			t.Fatalf("claim targeted a locked or already claimed row: %+v, %v", got.record, got.err)
		}
		claimed[got.record.Target.ID] = got.record
	}
	if len(claimed) != 7 {
		t.Fatalf("claimed %d of 7 available rows", len(claimed))
	}
	if err = lock.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	got := claimWorkbenchRecord(t, other)
	if got.Target != oldest {
		t.Fatalf("claim after lock release=%+v, want %+v", got.Target, oldest)
	}
	assertWorkbenchClaim(t, pool, oldest.ID, got.RefreshedAtForTest())
	assertNoWorkbenchDue(t, r)
	if err = other.ReleaseWorkbench(ctx, oldest.ID, got.RefreshedAtForTest()); err != nil {
		t.Fatal(err)
	}
	assertNoWorkbenchDue(t, r)
	ageWorkbenchClaim(t, pool, oldest.ID)
	next := claimWorkbenchRecord(t, r)
	if next.Target.ID != oldest.ID || next.RefreshedAtForTest().Equal(got.RefreshedAtForTest()) {
		t.Fatalf("cooldown retry reused a claim: %+v", next)
	}
}

func TestProjectWorkbenchPostgresExpiredClaimCannotWrite(t *testing.T) {
	r, pool, workspace, user := newPostgresFixture(t, "workbench-claim-expired")
	target := testWorkbenchTarget(workspace, user)
	snapshot := seedWorkbenchClaim(t, r, pool, target)
	active := claimWorkbenchRecord(t, r)
	assertWorkbenchClaim(t, pool, target.ID, active.RefreshedAtForTest())
	ageWorkbenchClaim(t, pool, target.ID)
	expired, _ := readBatchedWorkbench(t, r, target, 0)
	assertWorkbenchClaimCannotWrite(t, r, expired.AsClaimedForTest(), snapshot)
	saved, page := readBatchedWorkbench(t, r, target, 0)
	if saved.Version != active.Version || saved.Snapshot.Stale || len(page.Events) != 1 {
		t.Fatalf("expired observation changed the projection or retained facts: %+v, %+v", saved, page)
	}
	if err := r.ReleaseWorkbench(t.Context(), target.ID, expired.RefreshedAtForTest()); err != nil {
		t.Fatal(err)
	}
	next := claimWorkbenchRecord(t, r)
	if next.Target != target || next.RefreshedAtForTest().Equal(expired.RefreshedAtForTest()) {
		t.Fatalf("expired row was not claimed again: %+v", next)
	}
}

func TestProjectWorkbenchPostgresClaimCoexistsWithForegroundAndLegacyNext(t *testing.T) {
	r, pool, workspace, user := newPostgresFixture(t, "workbench-claim-mixed")
	target := testWorkbenchTarget(workspace, user)
	snapshot := seedWorkbenchClaim(t, r, pool, target)
	claimed := claimWorkbenchRecord(t, r)
	registerClaimTarget(t, r, target)
	foreground, _ := readBatchedWorkbench(t, r, target, 0)
	if err := r.MarkWorkbenchStaleForTest(t.Context(), foreground, "foreground_error"); err != nil {
		t.Fatal(err)
	}
	marked, _ := readBatchedWorkbench(t, r, target, 0)
	if marked.Snapshot.StaleReason != "foreground_error" {
		t.Fatalf("ordinary mark was rejected while claim active: %+v", marked)
	}
	assertWorkbenchClaim(t, pool, target.ID, claimed.RefreshedAtForTest())
	latest, err := r.CommitWorkbench(t.Context(), foreground, snapshot, nil, 0)
	if err != nil || latest.Stale {
		t.Fatalf("foreground commit while claim active=%+v, %v", latest, err)
	}
	assertWorkbenchClaim(t, pool, target.ID, claimed.RefreshedAtForTest())
	assertWorkbenchClaimCannotWrite(t, r, claimed, snapshot)
	if err = r.ReleaseWorkbench(t.Context(), target.ID, claimed.RefreshedAtForTest()); err != nil {
		t.Fatal(err)
	}
	var released bool
	if err = pool.QueryRow(t.Context(), `SELECT refreshed_at<=clock_timestamp() FROM workspace_agent_project_workbenches WHERE id=$1`, target.ID).Scan(&released); err != nil || !released {
		t.Fatalf("the holder could not release after a foreground version change: %t, %v", released, err)
	}
	ageWorkbenchClaim(t, pool, target.ID)
	claimed = claimWorkbenchRecord(t, r)
	legacy, err := r.NextWorkbench(t.Context())
	if err != nil || legacy != target {
		t.Fatalf("legacy pick after a new claim=%+v, %v", legacy, err)
	}
	ordinary, _ := readBatchedWorkbench(t, r, legacy, 0)
	if ordinary.Version != claimed.Version || ordinary.Target.Scope != claimed.Target.Scope || ordinary.RefreshedAtForTest().Equal(claimed.RefreshedAtForTest()) {
		t.Fatalf("legacy pick must change only the token: ordinary=%+v, claimed=%+v", ordinary, claimed)
	}
	assertWorkbenchClaimCannotWrite(t, r, claimed, snapshot)
	source := api.ProjectSourceEvent{SchemaVersion: 1, EventID: "shared-event", Type: "thread.updated", OccurredAt: snapshot.ObservedAt}
	first, err := r.CommitWorkbench(t.Context(), ordinary, snapshot, []api.ProjectSourceEvent{source}, 0)
	if err != nil || first.Watermark != latest.Watermark+1 {
		t.Fatalf("ordinary commit after legacy pick=%+v, %v", first, err)
	}
	ageWorkbenchClaim(t, pool, target.ID)
	replay, err := r.CommitWorkbench(t.Context(), claimWorkbenchRecord(t, r), snapshot, []api.ProjectSourceEvent{source}, 0)
	if err != nil || replay.Watermark != first.Watermark {
		t.Fatalf("claimed replay duplicated a legacy event: %+v, %v", replay, err)
	}
}

func TestProjectWorkbenchPostgresLegacyObservationStartsBeforeClaim(t *testing.T) {
	t.Run("legacy commit wins", func(t *testing.T) {
		observation := startLegacyThenClaimWorkbench(t)
		if err := observation.commitLegacy(t.Context()); err != nil {
			t.Fatal(err)
		}
		current := observation.assertStoredOnce(t, observation.legacy.Version+1)
		if !current.RefreshedAtForTest().Before(observation.claim.RefreshedAtForTest()) {
			t.Fatal("legacy commit did not replace the claim token")
		}
		assertWorkbenchClaimCannotWrite(t, observation.repo, observation.claim, observation.snapshot)
		ageWorkbenchClaim(t, observation.pool, observation.legacy.Target.ID)
		observation.claim = claimWorkbenchRecord(t, observation.repo)
		observation.commitClaim(t)
		observation.assertStoredOnce(t, observation.legacy.Version+2)
	})
	t.Run("legacy failure invalidates token without changing version", func(t *testing.T) {
		observation := startLegacyThenClaimWorkbench(t)
		if changed, err := observation.markLegacyStale(t.Context()); err != nil || !changed {
			t.Fatalf("legacy failure did not mark the projection: changed=%t, err=%v", changed, err)
		}
		failed, page := readBatchedWorkbench(t, observation.repo, observation.legacy.Target, 0)
		if failed.Version != observation.claim.Version || failed.Snapshot.StaleReason != "legacy_source_unavailable" ||
			!failed.RefreshedAtForTest().Before(observation.claim.RefreshedAtForTest()) || len(page.Events) != 1 {
			t.Fatalf("legacy failure did not replace only the token and stale state: %+v, %+v", failed, page)
		}
		assertWorkbenchClaimCannotWrite(t, observation.repo, observation.claim, observation.snapshot)
		stillFailed, _ := readBatchedWorkbench(t, observation.repo, observation.legacy.Target, 0)
		if !stillFailed.Snapshot.Stale || stillFailed.Snapshot.StaleReason != "legacy_source_unavailable" {
			t.Fatalf("workbench without the current token changed the legacy failure: %+v", stillFailed.Snapshot)
		}
		ageWorkbenchClaim(t, observation.pool, observation.legacy.Target.ID)
		observation.claim = claimWorkbenchRecord(t, observation.repo)
		observation.commitClaim(t)
		observation.assertStoredOnce(t, observation.legacy.Version+1)
	})
	t.Run("claimed commit wins", func(t *testing.T) {
		observation := startLegacyThenClaimWorkbench(t)
		observation.commitClaim(t)
		if err := observation.commitLegacy(t.Context()); !errors.Is(err, workspaceagent.ErrConflict) {
			t.Fatalf("legacy observer committed with an outdated version: %v", err)
		}
		if changed, err := observation.markLegacyStale(t.Context()); err != nil || changed {
			t.Fatalf("legacy observer marked stale with an outdated version: changed=%t, err=%v", changed, err)
		}
		assertWorkbenchClaim(t, observation.pool, observation.legacy.Target.ID, observation.claim.RefreshedAtForTest())
		observation.assertStoredOnce(t, observation.legacy.Version+1)
		oldTarget, err := observation.repo.NextWorkbench(t.Context())
		if err != nil || oldTarget != observation.legacy.Target {
			t.Fatalf("legacy replay did not select the committed target: %+v, %v", oldTarget, err)
		}
		observation.legacy, _ = readBatchedWorkbench(t, observation.repo, oldTarget, 0)
		if err := observation.commitLegacy(t.Context()); err != nil {
			t.Fatal(err)
		}
		observation.assertStoredOnce(t, observation.legacy.Version+1)
	})
}

type mixedWorkbenchObservation struct {
	repo          *workspaceagent.PostgresRepository
	pool          *pgxpool.Pool
	legacy, claim workspaceagent.WorkbenchRecord
	snapshot      api.ProjectWorkbenchSnapshot
	source        api.ProjectSourceEvent
}

func startLegacyThenClaimWorkbench(t *testing.T) mixedWorkbenchObservation {
	t.Helper()
	r, pool, workspace, user := newPostgresFixture(t, "workbench-legacy-first")
	target := testWorkbenchTarget(workspace, user)
	snapshot := seedWorkbenchClaim(t, r, pool, target)
	oldTarget, err := r.NextWorkbench(t.Context())
	if err != nil || oldTarget != target {
		t.Fatalf("legacy observer did not select the target: %+v, %v", oldTarget, err)
	}
	legacy, _ := readBatchedWorkbench(t, r, target, 0)
	ageWorkbenchClaim(t, pool, target.ID)
	claimed := claimWorkbenchRecord(t, r)
	if claimed.Version != legacy.Version || claimed.Target != target {
		t.Fatalf("new claim changed the old observer's captured scope or version: %+v", claimed)
	}
	assertWorkbenchClaim(t, pool, target.ID, claimed.RefreshedAtForTest())
	snapshot.SourceCursor = 1
	source := api.ProjectSourceEvent{SchemaVersion: 1, EventID: "mixed-version-event", Type: "thread.updated", OccurredAt: snapshot.ObservedAt}
	return mixedWorkbenchObservation{repo: r, pool: pool, legacy: legacy, claim: claimed, snapshot: snapshot, source: source}
}

func (o mixedWorkbenchObservation) commitClaim(t *testing.T) {
	t.Helper()
	if _, err := o.repo.CommitWorkbench(t.Context(), o.claim, o.snapshot, []api.ProjectSourceEvent{o.source}, 0); err != nil {
		t.Fatal(err)
	}
}

func (o mixedWorkbenchObservation) commitLegacy(ctx context.Context) error {
	tx, err := o.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	target := o.legacy.Target
	scope := environment.ProjectMutationScope{User: target.UserID, Workspace: target.Scope.WorkspaceID, Project: target.Scope.ProjectID}
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, environment.ProjectMutationLockKey(scope)); err != nil {
		return err
	}
	var purging bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM workspace_agent_project_purges WHERE user_id=$1 AND workspace_id=$2 AND project_id=$3)`, scope.User, scope.Workspace, scope.Project).Scan(&purging); err != nil {
		return err
	}
	if purging {
		return workspaceagent.ErrConflict
	}
	var version uint64
	var scopeKey string
	if err = tx.QueryRow(ctx, `SELECT version,target->'Scope'->>'key' FROM workspace_agent_project_workbenches WHERE id=$1 FOR UPDATE`, target.ID).Scan(&version, &scopeKey); err != nil {
		return err
	}
	if version != o.legacy.Version || scopeKey != target.Scope.Key || scopeKey != o.snapshot.Scope.Key {
		return workspaceagent.ErrConflict
	}
	snapshot := o.snapshot
	snapshot.Watermark = o.legacy.Snapshot.Watermark
	if err = o.appendLegacySource(ctx, tx, &snapshot); err != nil {
		return err
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE workspace_agent_project_workbenches SET snapshot=$2,version=version+1,sequence=$3,source_cursor=$4,dispatch_cursor=$5,signature=$6,retained_after=$7,refreshed_at=$8 WHERE id=$1`,
		target.ID, data, snapshot.Watermark, snapshot.SourceCursor, o.legacy.DispatchCursor, o.legacy.Signature, o.legacy.RetainedAfter, time.Now().UTC()); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM workspace_agent_project_workbench_events WHERE scope_id=$1 AND sequence<=$2`, target.ID, o.legacy.RetainedAfter); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (o mixedWorkbenchObservation) appendLegacySource(ctx context.Context, tx pgx.Tx, snapshot *api.ProjectWorkbenchSnapshot) error {
	id := o.legacy.Target.ID
	cause := snapshot.Scope.Key + ":" + o.source.EventID
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM workspace_agent_project_workbench_events WHERE scope_id=$1 AND cause=$2)`, id, cause).Scan(&exists); err != nil {
		return err
	}
	if exists {
		return nil
	}
	snapshot.Watermark++
	event := api.ProjectWorkbenchEvent{SchemaVersion: 1, ScopeKey: snapshot.Scope.Key, ProjectSequence: snapshot.Watermark, EventID: o.source.EventID, Type: o.source.Type, OccurredAt: o.source.OccurredAt, Snapshot: snapshot}
	data, err := json.Marshal(event)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO workspace_agent_project_workbench_events(scope_id,sequence,cause,document) VALUES($1,$2,$3,$4)`, id, event.ProjectSequence, cause, data)
	return err
}

func (o mixedWorkbenchObservation) markLegacyStale(ctx context.Context) (bool, error) {
	tag, err := o.pool.Exec(ctx, `UPDATE workspace_agent_project_workbenches SET refreshed_at=$2,
	snapshot=CASE WHEN snapshot IS NULL THEN NULL ELSE jsonb_set(jsonb_set(snapshot,'{stale}','true'),'{staleReason}',to_jsonb($3::text)) END WHERE id=$1 AND version=$4 AND target->'Scope'->>'key'=$5`,
		o.legacy.Target.ID, time.Now().UTC(), "legacy_source_unavailable", o.legacy.Version, o.legacy.Target.Scope.Key)
	return tag.RowsAffected() == 1, err
}

func (o mixedWorkbenchObservation) assertStoredOnce(t *testing.T, version uint64) workspaceagent.WorkbenchRecord {
	t.Helper()
	record, page := readBatchedWorkbench(t, o.repo, o.legacy.Target, 0)
	if record.Version != version || record.Snapshot.Stale || record.Snapshot.SourceCursor != 1 || record.Snapshot.Watermark != 2 ||
		len(page.Events) != 2 || page.Events[0].Type != "projection.updated" || page.Events[1].EventID != o.source.EventID {
		t.Fatalf("unexpected mixed-version snapshot or event stream: %+v, %+v", record, page)
	}
	return record
}

func TestProjectWorkbenchPostgresNewGenerationCanClaimImmediately(t *testing.T) {
	r, pool, workspace, user := newPostgresFixture(t, "workbench-claim-generation")
	oldTarget := testWorkbenchTarget(workspace, user)
	snapshot := seedWorkbenchClaim(t, r, pool, oldTarget)
	old := claimWorkbenchRecord(t, r)
	newTarget := oldTarget
	newTarget.Scope.RuntimeGeneration++
	newTarget.Scope.Key = workspaceagent.DispatchHashForTest([]any{newTarget.ID, newTarget.Scope.RuntimeGeneration})
	registerClaimTarget(t, r, newTarget)
	current := claimWorkbenchRecord(t, r)
	if current.Target != newTarget || current.Version != old.Version+1 || current.Snapshot.Scope != oldTarget.Scope {
		t.Fatalf("new runtime generation did not take over the target: %+v", current)
	}
	assertWorkbenchClaimCannotWrite(t, r, old, snapshot)
	if err := r.ReleaseWorkbench(t.Context(), oldTarget.ID, old.RefreshedAtForTest()); err != nil {
		t.Fatal(err)
	}
	assertWorkbenchClaim(t, pool, newTarget.ID, current.RefreshedAtForTest())
	assertNoWorkbenchDue(t, r)
	snapshot.Scope = newTarget.Scope
	latest, err := r.CommitWorkbench(t.Context(), current, snapshot, nil, 0)
	if err != nil || latest.Watermark != 2 || latest.Stale {
		t.Fatalf("new runtime generation commit=%+v, %v", latest, err)
	}
}

func registerClaimTarget(t *testing.T, r *workspaceagent.PostgresRepository, target workspaceagent.WorkbenchTarget) {
	t.Helper()
	if err := r.RegisterWorkbench(t.Context(), target); err != nil {
		t.Fatal(err)
	}
}

func seedWorkbenchClaim(t *testing.T, r *workspaceagent.PostgresRepository, pool *pgxpool.Pool, target workspaceagent.WorkbenchTarget) api.ProjectWorkbenchSnapshot {
	t.Helper()
	registerClaimTarget(t, r, target)
	record, _ := readBatchedWorkbench(t, r, target, 0)
	initial := api.ProjectWorkbenchSnapshot{SchemaVersion: 1, Scope: target.Scope, ObservedAt: time.Now().UTC()}
	snapshot, err := r.CommitWorkbench(t.Context(), record, initial, nil, 0)
	if err != nil || snapshot.Watermark != 1 {
		t.Fatalf("seed snapshot=%+v, %v", snapshot, err)
	}
	ageWorkbenchClaim(t, pool, target.ID)
	return snapshot
}

func ageWorkbenchClaim(t *testing.T, pool *pgxpool.Pool, id string) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), `UPDATE workspace_agent_project_workbenches SET refreshed_at=clock_timestamp()-interval '2 seconds' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
}

func claimWorkbenchRecord(t *testing.T, r *workspaceagent.PostgresRepository) workspaceagent.WorkbenchRecord {
	t.Helper()
	claimed, err := r.ClaimWorkbench(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return claimed
}

func assertWorkbenchClaim(t *testing.T, pool *pgxpool.Pool, id string, expected time.Time) {
	t.Helper()
	var current, now time.Time
	if err := pool.QueryRow(t.Context(), `SELECT refreshed_at,clock_timestamp() FROM workspace_agent_project_workbenches WHERE id=$1`, id).Scan(&current, &now); err != nil {
		t.Fatal(err)
	}
	if !current.Equal(expected) || !current.After(now) || current.Sub(now) > 20*time.Second {
		t.Fatalf("token=%v, want future token %v, database clock=%v", current, expected, now)
	}
}

func assertNoWorkbenchDue(t *testing.T, r *workspaceagent.PostgresRepository) {
	t.Helper()
	if claimed, err := r.ClaimWorkbench(t.Context()); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("unexpected due target=%+v, %v", claimed, err)
	}
}

func assertWorkbenchClaimCannotWrite(t *testing.T, r *workspaceagent.PostgresRepository, record workspaceagent.WorkbenchRecord, snapshot api.ProjectWorkbenchSnapshot) {
	t.Helper()
	source := api.ProjectSourceEvent{SchemaVersion: 1, EventID: "invalidated-observer-event", Type: "thread.updated", OccurredAt: snapshot.ObservedAt}
	if _, err := r.CommitWorkbench(t.Context(), record, snapshot, []api.ProjectSourceEvent{source}, 0); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("invalidated observer committed: %v", err)
	}
	if err := r.MarkWorkbenchStale(t.Context(), record, "source_unavailable"); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("invalidated observer marked stale: %v", err)
	}
}
