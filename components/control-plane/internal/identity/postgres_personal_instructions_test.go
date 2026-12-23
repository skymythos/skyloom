package identity_test

import (
	"errors"
	"testing"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

func TestPostgresPersonalInstructionsCurrentAndHistoryAreAtomic(t *testing.T) {
	pool, repository, err := identity.OpenPostgres(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	user := identity.User{ID: "00000000-0000-4000-8000-000000000034", Email: "instructions@example.com", Status: identity.UserActive}
	if err := repository.CreateUser(t.Context(), user); err != nil {
		t.Fatal(err)
	}
	service := identity.NewService(repository)
	principal := identity.Principal{SubjectID: user.ID}
	first, err := service.SavePersonalInstructions(t.Context(), principal, identity.SavePersonalInstructionsInput{Text: "first", Enabled: true})
	if err != nil || first.Revision != 1 {
		t.Fatalf("first=%#v err=%v", first, err)
	}
	if _, err := service.SavePersonalInstructions(t.Context(), principal, identity.SavePersonalInstructionsInput{Text: "stale", ExpectedRevision: 0}); !errors.Is(err, identity.ErrConflict) {
		t.Fatalf("CAS err=%v", err)
	}
	// 人为让历史插入失败；当前快照必须随事务回滚。
	if _, err := pool.Exec(t.Context(), `CREATE FUNCTION fail_personal_instruction_history() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected history failure'; END $$`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `CREATE TRIGGER fail_personal_instruction_history BEFORE INSERT ON personal_instruction_versions FOR EACH ROW EXECUTE FUNCTION fail_personal_instruction_history()`); err != nil {
		t.Fatal(err)
	}
	if _, err := service.SavePersonalInstructions(t.Context(), principal, identity.SavePersonalInstructionsInput{Text: "second", ExpectedRevision: 1}); err == nil {
		t.Fatal("history failure did not abort save")
	}
	current, err := service.GetPersonalInstructions(t.Context(), principal)
	if err != nil || current.Revision != 1 || current.Text != "first" {
		t.Fatalf("rolled-back current=%#v err=%v", current, err)
	}
	if _, err := pool.Exec(t.Context(), `DROP TRIGGER fail_personal_instruction_history ON personal_instruction_versions`); err != nil {
		t.Fatal(err)
	}
	second, err := service.SavePersonalInstructions(t.Context(), principal, identity.SavePersonalInstructionsInput{Text: "second", ExpectedRevision: 1})
	if err != nil || second.Revision != 2 {
		t.Fatalf("second=%#v err=%v", second, err)
	}
	items, err := service.ListPersonalInstructionVersions(t.Context(), principal)
	if err != nil || len(items) != 2 || items[0].Revision != 2 || items[1].Revision != 1 {
		t.Fatalf("history=%#v err=%v", items, err)
	}
	if err := repository.Migrate(t.Context()); err != nil {
		t.Fatalf("migration replay: %v", err)
	}
}
