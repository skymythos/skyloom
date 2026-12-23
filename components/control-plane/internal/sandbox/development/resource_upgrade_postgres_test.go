package developmentenvironment

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/google/uuid"
)

// 真正的 PostgreSQL 保存和恢复必须保留完整 journal，并只在最终 CAS 中提交 CPU/MEM。
func TestResourceUpgradePostgresJournalAndCommitPreserveDataIdentity(t *testing.T) {
	pool, _, err := identity.OpenPostgres(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repository := NewPostgresRepository(pool)
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	userID := uuid.NewString()
	if _, err = pool.Exec(t.Context(), "INSERT INTO users(id,email,display_name,status,password_hash,created_at,updated_at) VALUES($1,$2,'Resource Upgrade','active','not-used',$3,$3)", userID, userID+"@example.test", time.Now()); err != nil {
		t.Fatal(err)
	}
	service, memoryRepository, _, owner, environment := resourceUpgradeFixture(t)
	if _, err = service.Stop(t.Context(), owner, environment.ID); err != nil {
		t.Fatal(err)
	}
	record := memoryRepository.values[owner.SubjectID]
	record.UserID = userID
	stored, err := repository.CreatePersonalEnvironment(t.Context(), record)
	if err != nil {
		t.Fatal(err)
	}
	service.repository = repository
	request := upgradeRequest(environment)
	journaled, err := service.beginResourceUpgrade(t.Context(), stored, request)
	if err != nil {
		t.Fatal(err)
	}
	reloaded, err := repository.GetPersonalEnvironment(t.Context(), userID)
	if err != nil || reloaded.CPUMillis != 2000 || string(reloaded.ResourceUpgradeJSON) != string(journaled.ResourceUpgradeJSON) && !sameJSON(reloaded.ResourceUpgradeJSON, journaled.ResourceUpgradeJSON) {
		t.Fatalf("journal roundtrip: %+v %v", reloaded, err)
	}
	journal, err := readResourceUpgradeJournal(reloaded)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.finishResourceUpgrade(t.Context(), reloaded, journal); err != nil {
		t.Fatal(err)
	}
	result, err := repository.GetPersonalEnvironment(t.Context(), userID)
	if err != nil || result.Size != "enhanced" || result.CPUMillis != 4000 || result.MemoryMiB != 8192 || result.CPULimitMillis != 4000 || result.MemoryLimitMiB != 8192 || resourceUpgradeActive(result) {
		t.Fatalf("committed=%+v %v", result, err)
	}
	if result.WorkspaceIdentity != stored.WorkspaceIdentity || result.Handle != stored.Handle || result.Image != stored.Image || result.WorkspaceSizeGiB != stored.WorkspaceSizeGiB || result.RuntimeRevision != stored.RuntimeRevision || !sameJSON(result.AgentCLIPlanJSON, stored.AgentCLIPlanJSON) {
		t.Fatal("CPU/MEM commit rewrote persistent identity or image")
	}
	if !resourceUpgradeCompleted(result, request) {
		t.Fatal("PG commit did not retain the completion receipt")
	}
	if _, err = repository.SavePersonalEnvironmentResourceUpgrade(t.Context(), reloaded, reloaded.Revision); !errors.Is(err, ErrPersonalEnvironmentRevisionConflict) {
		t.Fatalf("stale commit=%v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM user_personal_development_environments WHERE user_id=$1", userID)
	})
}

func sameJSON(a, b json.RawMessage) bool {
	var left, right any
	if json.Unmarshal(a, &left) != nil || json.Unmarshal(b, &right) != nil {
		return false
	}
	x, _ := json.Marshal(left)
	y, _ := json.Marshal(right)
	return string(x) == string(y)
}
