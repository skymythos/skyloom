package workspaceagent_test

import (
	"encoding/json"
	"fmt"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"testing"
)

func createLegacyClonePageHistory(t *testing.T, pg *workspaceagent.PostgresRepository, workspace, user string) map[string]workspaceagent.RepositoryCloneRecord {
	t.Helper()
	expected := make(map[string]workspaceagent.RepositoryCloneRecord, 101)
	for i := range 101 {
		source := projectClonePathRecord(workspace, user, fmt.Sprintf("repo-%016x/Repo", i))
		if _, err := pg.CreateRepositoryClone(t.Context(), source, 20); err != nil {
			t.Fatal(err)
		}
		if _, err := pg.PoolForTest().Exec(t.Context(), `UPDATE workspace_agent_repository_clone_jobs SET state='failed',error_code='chat.repository_clone_failed' WHERE id=$1`, source.ID); err != nil {
			t.Fatal(err)
		}
		source.State = workspaceagent.RepositoryCloneFailed
		expected[source.ID] = source
	}
	return expected
}

func TestLegacyCloneHandoffPaginates101Records(t *testing.T) {
	pg, pool, workspace, user := newPostgresFixture(t, "clone-handoff-pages")
	expected := createLegacyClonePageHistory(t, pg, workspace, user)
	transport := &legacyCloneTransport{}
	repo := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{PostgresRepository: pg, Transport: transport})
	if err := repo.EnsureLegacyClonesForTest(t.Context(), user, workspace); err != nil {
		t.Fatal(err)
	}
	if !transport.ready || len(transport.records) != 101 {
		t.Fatalf("handoff finished without every page: ready=%v records=%d", transport.ready, len(transport.records))
	}
	var sizes []int
	seen := make(map[string]bool, 101)
	for _, request := range transport.requests {
		if request.Operation != "clone.legacy.import" {
			continue
		}
		var records []workspaceagent.RepositoryCloneRecord
		if err := json.Unmarshal(request.Value, &records); err != nil {
			t.Fatal(err)
		}
		sizes = append(sizes, len(records))
		for _, record := range records {
			prior, exists := expected[record.ID]
			if !exists || seen[record.ID] || record.RequestID != prior.RequestID || record.RequestSHA256 != prior.RequestSHA256 || record.State != workspaceagent.RepositoryCloneFailed {
				t.Fatalf("page lost, duplicated or changed source identity: %+v", record)
			}
			seen[record.ID] = true
		}
	}
	if len(sizes) != 2 || sizes[0] != 100 || sizes[1] != 1 || len(seen) != 101 {
		t.Fatalf("handoff violated the 100-record page contract: sizes=%v unique=%d", sizes, len(seen))
	}
	var acknowledged int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM workspace_agent_repository_clone_jobs WHERE user_id::text=$1 AND migrated_at IS NOT NULL AND migrated_state='failed' AND state='failed'`, user).Scan(&acknowledged); err != nil || acknowledged != 101 {
		t.Fatalf("source receipts incomplete or results changed: %d %v", acknowledged, err)
	}
}
