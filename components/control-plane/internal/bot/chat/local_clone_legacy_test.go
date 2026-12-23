package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// 传输替身只模拟持久接收与故障点；真实 SQLite 状态与预算在 Runner 合同测试验证。
type legacyCloneTransport struct {
	ready        bool
	records      map[string]workspaceagent.RepositoryCloneRecord
	requests     []api.Request
	failImport   bool
	beforeImport func()
}

func (f *legacyCloneTransport) CallAgentConversation(_ context.Context, _ string, q api.Request) (api.Response, error) {
	f.requests = append(f.requests, q)
	if f.records == nil {
		f.records = map[string]workspaceagent.RepositoryCloneRecord{}
	}
	var out any = map[string]any{"accepted": true}
	switch q.Operation {
	case "clone.legacy.status":
		out = map[string]any{"ready": f.ready}
	case "clone.legacy.finish":
		f.ready = true
	case "clone.legacy.import":
		if f.beforeImport != nil {
			f.beforeImport()
		}
		if err := f.receiveLegacyClones(q.Value); err != nil {
			return api.Response{}, err
		}
		if f.failImport {
			f.failImport = false
			return api.Response{}, workspaceagent.ErrAgentServerUnavailable
		}
	case "clone.list":
		out = f.list(q)
	case "clone.create":
		if !f.ready {
			return api.Response{}, workspaceagent.ErrConflict
		}
		var record workspaceagent.RepositoryCloneRecord
		if err := json.Unmarshal(q.Value, &record); err != nil {
			return api.Response{}, err
		}
		f.records[record.ID] = record
		out = map[string]any{"record": record, "fresh": false}
	}
	data, err := json.Marshal(out)
	return api.Response{Data: data}, err
}

func (f *legacyCloneTransport) receiveLegacyClones(data []byte) error {
	var records []workspaceagent.RepositoryCloneRecord
	if err := json.Unmarshal(data, &records); err != nil {
		return err
	}
	for _, record := range records {
		if prior, exists := f.records[record.ID]; !exists || prior.State == workspaceagent.RepositoryCloneRunning {
			f.records[record.ID] = record
		}
	}
	return nil
}

func (f *legacyCloneTransport) list(q api.Request) []workspaceagent.RepositoryCloneRecord {
	out := []workspaceagent.RepositoryCloneRecord{}
	for _, record := range f.records {
		if record.WorkspaceID == q.WorkspaceID && record.ProjectID == q.ProjectID {
			out = append(out, record)
		}
	}
	return out
}

func TestLegacyCloneHandoffReplaysAfterUnknownLocalAcknowledgement(t *testing.T) {
	pg, pool, ws, user := newPostgresFixture(t, "clone-handoff-replay")
	source := projectClonePathRecord(ws, user, "repo-1111111111111111/MyRepo")
	if _, err := pg.CreateRepositoryClone(t.Context(), source, 20); err != nil {
		t.Fatal(err)
	}
	transport := &legacyCloneTransport{failImport: true}
	repo := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{PostgresRepository: pg, Transport: transport, CloneDispatch: func(workspaceagent.RepositoryCloneRecord) {}})
	if err := repo.EnsureLegacyClonesForTest(t.Context(), user, ws); !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
		t.Fatalf("unknown local commit was hidden: %v", err)
	}
	var acknowledged bool
	if err := pool.QueryRow(t.Context(), `SELECT migrated_at IS NOT NULL FROM workspace_agent_repository_clone_jobs WHERE id=$1`, source.ID).Scan(&acknowledged); err != nil || acknowledged {
		t.Fatalf("PG acknowledged before Sandbox confirmation: %v %v", acknowledged, err)
	}
	if err := repo.EnsureLegacyClonesForTest(t.Context(), user, ws); err != nil {
		t.Fatal(err)
	}
	if len(transport.records) != 1 || transport.records[source.ID].RequestSHA256 != source.RequestSHA256 || !transport.ready {
		t.Fatalf("non-idempotent handoff: %+v", transport)
	}
	var state, migratedState string
	if err := pool.QueryRow(t.Context(), `SELECT state,migrated_state FROM workspace_agent_repository_clone_jobs WHERE id=$1`, source.ID).Scan(&state, &migratedState); err != nil || state != workspaceagent.RepositoryCloneQueued || migratedState != workspaceagent.RepositoryCloneQueued {
		t.Fatalf("source was executed or falsely completed: %s/%s %v", state, migratedState, err)
	}
}

func TestLegacyCloneHandoffResumesAfterPGReceiptFailure(t *testing.T) {
	pg, pool, ws, user := newPostgresFixture(t, "clone-handoff-pg-failure")
	source := projectClonePathRecord(ws, user, "repo-1111111111111111/MyRepo")
	if _, err := pg.CreateRepositoryClone(t.Context(), source, 20); err != nil {
		t.Fatal(err)
	}
	_, err := pool.Exec(t.Context(), `CREATE FUNCTION fail_clone_handoff() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected receipt failure'; END $$; CREATE TRIGGER fail_clone_handoff BEFORE UPDATE ON workspace_agent_repository_clone_jobs FOR EACH ROW EXECUTE FUNCTION fail_clone_handoff()`)
	if err != nil {
		t.Fatal(err)
	}
	transport := &legacyCloneTransport{}
	repo := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{PostgresRepository: pg, Transport: transport})
	if err = repo.EnsureLegacyClonesForTest(t.Context(), user, ws); err == nil || transport.ready || len(transport.records) != 1 {
		t.Fatalf("receipt failure opened execution or lost import: ready=%v records=%d err=%v", transport.ready, len(transport.records), err)
	}
	if _, err = pool.Exec(t.Context(), `DROP TRIGGER fail_clone_handoff ON workspace_agent_repository_clone_jobs`); err != nil {
		t.Fatal(err)
	}
	if err = repo.EnsureLegacyClonesForTest(t.Context(), user, ws); err != nil || !transport.ready || len(transport.records) != 1 {
		t.Fatalf("receipt retry failed: %+v %v", transport, err)
	}
}

func TestLegacyCloneTransferWorkerNeverExecutesGit(t *testing.T) {
	pg, _, ws, user := newPostgresFixture(t, "clone-transfer-worker")
	source := projectClonePathRecord(ws, user, "repo-1111111111111111/MyRepo")
	if _, err := pg.CreateRepositoryClone(t.Context(), source, 20); err != nil {
		t.Fatal(err)
	}
	transport := &legacyCloneTransport{}
	local := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{PostgresRepository: pg, Transport: transport})
	principals := clonePrincipalResolver{identity.Principal{SubjectID: user, WorkspaceIDs: []string{ws}}}
	queue := workspaceagent.LegacyProjectRepositoryCloneTransfer{LocalConversationRepository: local, Principals: principals}
	worker, err := workspaceagent.NewRepositoryCloneWorker(workspaceagent.RepositoryCloneWorkerConfig{Repository: queue, Application: &workspaceagent.Application{}, Principals: principals, WorkerID: "handoff-worker"})
	if err != nil {
		t.Fatal(err)
	}
	processed, err := worker.ProcessOne(t.Context())
	if err != nil || processed || len(transport.records) != 1 {
		t.Fatalf("transfer exposed an executable PG claim: processed=%v records=%d err=%v", processed, len(transport.records), err)
	}
	if _, err = queue.ClaimRepositoryClone(t.Context(), "ignored", time.Minute, time.Now().UTC()); !errors.Is(err, workspaceagent.ErrJobUnavailable) {
		t.Fatalf("PG source handed directly to executor: %v", err)
	}
}

func TestLocalCloneAfterHandoffUsesNoPostgresForCreateOrList(t *testing.T) {
	pg, pool, ws, user := newPostgresFixture(t, "clone-cutover")
	source := projectClonePathRecord(ws, user, "repo-1111111111111111/MyRepo")
	if _, err := pg.CreateRepositoryClone(t.Context(), source, 20); err != nil {
		t.Fatal(err)
	}
	transport := &legacyCloneTransport{}
	repo := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{PostgresRepository: pg, Transport: transport, CloneDispatch: func(workspaceagent.RepositoryCloneRecord) {}})
	if err := repo.EnsureLegacyClonesForTest(t.Context(), user, ws); err != nil {
		t.Fatal(err)
	}
	pool.Close()
	fresh := projectClonePathRecord(ws, user, "repo-2222222222222222/MyRepo")
	if _, err := repo.CreateRepositoryClone(t.Context(), fresh, 20); err != nil {
		t.Fatalf("new create still required PG: %v", err)
	}
	jobs, err := repo.ListProjectRepositoryClones(t.Context(), user, ws, source.ProjectID, "")
	if err != nil || len(jobs) != 2 {
		t.Fatalf("local/source IDs duplicated or history lost after PG retirement: %+v, %v", jobs, err)
	}
}

func TestLegacyCloneTransferTracksOldRunningResultAndExpiry(t *testing.T) {
	pg, pool, ws, user := newPostgresFixture(t, "clone-running-transfer")
	for _, directory := range []string{"repo-1111111111111111/Live", "repo-2222222222222222/Expired"} {
		if _, err := pg.CreateRepositoryClone(t.Context(), projectClonePathRecord(ws, user, directory), 20); err != nil {
			t.Fatal(err)
		}
	}
	old := workspaceagent.ProjectRepositoryCloneQueue{PostgresRepository: pg}
	live, err := old.ClaimRepositoryClone(t.Context(), "old-worker", time.Hour, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	expired, err := old.ClaimRepositoryClone(t.Context(), "old-worker", time.Hour, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), `UPDATE workspace_agent_repository_clone_jobs SET lease_until=now()-interval '1 minute' WHERE id=$1`, expired.ID); err != nil {
		t.Fatal(err)
	}
	transport := &legacyCloneTransport{}
	queue := workspaceagent.LegacyProjectRepositoryCloneTransfer{LocalConversationRepository: workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{PostgresRepository: pg, Transport: transport}), Principals: clonePrincipalResolver{identity.Principal{SubjectID: user, WorkspaceIDs: []string{ws}}}}
	if err = queue.InterruptExpiredRepositoryClones(t.Context(), time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if transport.records[live.ID].State != workspaceagent.RepositoryCloneRunning || transport.records[expired.ID].State != workspaceagent.RepositoryCloneInterrupted {
		t.Fatalf("legacy execution was replayed or live state interrupted: %+v", transport.records)
	}
	if err = pg.CompleteRepositoryClone(t.Context(), live.ID, "old-worker", workspaceagent.RepositoryCloneSucceeded, live.Path, "", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if err = queue.InterruptExpiredRepositoryClones(t.Context(), time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if transport.records[live.ID].State != workspaceagent.RepositoryCloneSucceeded {
		t.Fatal("legacy completion did not release the local reservation")
	}
	if err = queue.InterruptExpiredRepositoryClones(t.Context(), time.Now().UTC()); err != nil {
		t.Fatalf("fully migrated source failed retirement poll: %v", err)
	}
}

func TestLocalConversationCloneListSharesLegacyCutover(t *testing.T) {
	pg, _, ws, user := newPostgresFixture(t, "conversation-clone-cutover")
	transport := &legacyCloneTransport{}
	repo := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{PostgresRepository: pg, Transport: transport, CloneDispatch: func(workspaceagent.RepositoryCloneRecord) {}})
	jobs, err := repo.ListRepositoryClones(t.Context(), user, ws, "conversation")
	if err != nil || len(jobs) != 0 || !transport.ready {
		t.Fatalf("conversation path bypassed user migration fence: %+v %v", jobs, err)
	}
	last := transport.requests[len(transport.requests)-1]
	if last.Operation != "clone.list" || last.ConversationID != "conversation" || last.ProjectID != "" {
		t.Fatalf("conversation scope changed: %+v", last)
	}
}

func TestLegacyClonePGReadFailureDoesNotBecomeEmptyHistory(t *testing.T) {
	pg, pool, ws, user := newPostgresFixture(t, "clone-migration-read-failure")
	pool.Close()
	transport := &legacyCloneTransport{}
	repo := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{PostgresRepository: pg, Transport: transport})
	if _, err := repo.ListProjectRepositoryClones(t.Context(), user, ws, "project", ""); err == nil || transport.ready {
		t.Fatalf("failed history read was treated as empty cutover: ready=%v err=%v", transport.ready, err)
	}
	(*repo.CloneDispatchPtrForTest()) = func(workspaceagent.RepositoryCloneRecord) { t.Error("migration failure dispatched Git") }
	if _, err := repo.CreateRepositoryClone(t.Context(), projectClonePathRecord(ws, user, "repo"), 20); err == nil {
		t.Fatal("new execution ignored failed legacy read")
	}
	if _, err := repo.ListRepositoryClones(t.Context(), user, ws, "conversation"); err == nil {
		t.Fatal("conversation execution ignored failed legacy read")
	}
	if err := repo.ReconcileRepositoryClones(t.Context(), identity.Principal{SubjectID: user, Status: identity.UserActive, WorkspaceIDs: []string{ws}}); err == nil {
		t.Fatal("reconcile ignored failed legacy read")
	}
}
