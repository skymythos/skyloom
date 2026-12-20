package skillworkspace_test

import (
	"errors"
	"reflect"
	"testing"
	"time"

	registry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	skillworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/workspace"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/skillworkspacetest"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type testStoringRepository interface {
	skillworkspace.Repository
	skillworkspace.TestStoringRepository
}

func storeWithFixture(t *testing.T, postgres bool) (testStoringRepository, skillworkspace.Draft) {
	t.Helper()
	var repository testStoringRepository = skillworkspacetest.NewMemoryRepository()
	if postgres {
		pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(pool.Close)
		persistent := skillworkspace.NewPostgresRepository(pool)
		if err = persistent.Migrate(t.Context()); err != nil {
			t.Fatal(err)
		}
		repository = persistent
	}
	clock := time.Date(2026, 11, 7, 1, 0, 0, 123456000, time.UTC)
	original := skillworkspace.Draft{ID: "stored-review", Scope: registry.ScopeWorkspace, WorkspaceID: "team", Name: "review", DisplayName: "Review", Owner: "Author display", OwnerUserID: "author", CreatedAt: clock, UpdatedBy: "previous-editor", UpdatedAt: clock.Add(time.Hour), Files: []skillworkspace.File{{Path: "SKILL.md", Mode: 0644, Data: []byte("Original content")}}}
	for range 2 {
		var err error
		original, err = repository.Store(t.Context(), original, original.Revision)
		if err != nil {
			t.Fatal(err)
		}
	}
	return repository, original
}

func rejectedStoreCandidate(original skillworkspace.Draft) skillworkspace.Draft {
	candidate := skillworkspacetest.CloneDraft(original)
	candidate.OwnerUserID, candidate.UpdatedBy = "attempted-author", "rejected-editor"
	candidate.CreatedAt, candidate.UpdatedAt = original.CreatedAt.Add(time.Hour), original.UpdatedAt.Add(time.Hour)
	candidate.DisplayName, candidate.Files[0].Data = "Rejected label", []byte("Rejected content")
	return candidate
}

func assertStoredDraftUnchanged(t *testing.T, repository skillworkspace.Repository, original skillworkspace.Draft) {
	t.Helper()
	retained, err := repository.Load(t.Context(), original.ID)
	if err != nil || !reflect.DeepEqual(retained, original) {
		t.Fatalf("rejected repository write changed content or audit = %#v, %v; original = %#v", retained, err, original)
	}
	if retained.OwnerUserID != original.OwnerUserID || retained.CreatedAt != original.CreatedAt || retained.UpdatedBy != original.UpdatedBy || retained.UpdatedAt != original.UpdatedAt {
		t.Fatal("rejected repository write changed creator/editor audit")
	}
}

func TestStoreWithDirectCASRejectsBeforeCallbackAndPreservesAudit(t *testing.T) {
	for _, postgres := range []bool{false, true} {
		t.Run(map[bool]string{false: "memory", true: "postgres"}[postgres], func(t *testing.T) {
			repository, original := storeWithFixture(t, postgres)
			for _, missing := range []bool{false, true} {
				t.Run(map[bool]string{false: "stale-existing", true: "missing-with-revision"}[missing], func(t *testing.T) {
					candidate := rejectedStoreCandidate(original)
					if missing {
						candidate.ID = "missing-draft"
					}
					calls := 0
					_, err := repository.StoreWith(t.Context(), candidate, original.Revision-1, func(skillworkspace.Draft) error { calls++; return nil })
					if !errors.Is(err, skillworkspace.ErrRevisionConflict) || calls != 0 {
						t.Fatalf("repository CAS = %v, callback calls=%d", err, calls)
					}
					assertStoredDraftUnchanged(t, repository, original)
					if !missing {
						return
					}
					if _, err = repository.Load(t.Context(), candidate.ID); !errors.Is(err, skillworkspace.ErrNotFound) {
						t.Fatalf("missing CAS created draft/audit = %v", err)
					}
				})
			}
		})
	}
}

func TestStoreWithDirectCallbackFailureRollsBackExistingAndNewDraft(t *testing.T) {
	for _, postgres := range []bool{false, true} {
		t.Run(map[bool]string{false: "memory", true: "postgres"}[postgres], func(t *testing.T) {
			repository, original := storeWithFixture(t, postgres)
			for _, create := range []bool{false, true} {
				t.Run(map[bool]string{false: "existing", true: "new"}[create], func(t *testing.T) {
					candidate, expected := rejectedStoreCandidate(original), original.Revision
					if create {
						candidate.ID, candidate.Name, expected = "new-draft", "new-review", 0
					}
					calls := 0
					failure := errors.New("runtime callback rejected")
					_, err := repository.StoreWith(t.Context(), candidate, expected, func(value skillworkspace.Draft) error {
						calls++
						if value.Revision != expected+1 || value.UpdatedBy != candidate.UpdatedBy {
							t.Fatalf("callback did not receive candidate revision/audit = %#v", value)
						}
						return failure
					})
					if !errors.Is(err, failure) || calls != 1 {
						t.Fatalf("callback failure = %v, calls=%d", err, calls)
					}
					assertStoredDraftUnchanged(t, repository, original)
					if !create {
						return
					}
					if _, err = repository.Load(t.Context(), candidate.ID); !errors.Is(err, skillworkspace.ErrNotFound) {
						t.Fatalf("callback failure committed new draft/audit = %v", err)
					}
				})
			}
		})
	}
}

func TestPostgresStoreWithBeginFailureReturnsErrorWithoutCallback(t *testing.T) {
	store, original := storeWithFixture(t, true)
	repository := store.(*skillworkspace.PostgresRepository)
	pool := skillworkspace.PostgresPool(repository)
	verifierPool, err := pgxpool.New(t.Context(), pool.Config().ConnString())
	if err != nil {
		t.Fatal(err)
	}
	defer verifierPool.Close()
	pool.Close()
	_, expectedErr := pool.Acquire(t.Context())
	if expectedErr == nil {
		t.Fatal("closed PostgreSQL pool unexpectedly accepted a connection")
	}
	calls := 0
	_, err = repository.StoreWith(t.Context(), rejectedStoreCandidate(original), original.Revision, func(skillworkspace.Draft) error { calls++; return nil })
	if !errors.Is(err, expectedErr) || calls != 0 {
		t.Fatalf("begin failure = %v, callback calls=%d", err, calls)
	}
	assertStoredDraftUnchanged(t, skillworkspace.NewPostgresRepository(verifierPool), original)
}

func TestPostgresStoreWithConstraintFailureRollsBackBeforeCallback(t *testing.T) {
	repository, original := storeWithFixture(t, true)
	candidate := rejectedStoreCandidate(original)
	candidate.WorkspaceID = ""
	calls := 0
	_, err := repository.StoreWith(t.Context(), candidate, original.Revision, func(skillworkspace.Draft) error { calls++; return nil })
	var databaseError *pgconn.PgError
	if !errors.As(err, &databaseError) || databaseError.Code != "23514" || calls != 0 {
		t.Fatalf("store constraint failure = %v, callback calls=%d", err, calls)
	}
	assertStoredDraftUnchanged(t, repository, original)
}

func TestPostgresStoreWithDeferredCommitFailureRollsBackAudit(t *testing.T) {
	store, original := storeWithFixture(t, true)
	repository := store.(*skillworkspace.PostgresRepository)
	_, err := skillworkspace.PostgresPool(repository).Exec(t.Context(), `CREATE FUNCTION reject_skill_commit() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN RAISE EXCEPTION 'deferred skill commit rejected' USING ERRCODE='23514'; END; $$;
CREATE CONSTRAINT TRIGGER reject_skill_commit AFTER INSERT OR UPDATE ON skill_workspace_drafts
DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION reject_skill_commit()`)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	_, err = repository.StoreWith(t.Context(), rejectedStoreCandidate(original), original.Revision, func(skillworkspace.Draft) error { calls++; return nil })
	var databaseError *pgconn.PgError
	if !errors.As(err, &databaseError) || databaseError.Code != "23514" || databaseError.Message != "deferred skill commit rejected" || calls != 1 {
		t.Fatalf("deferred commit failure = %v, callback calls=%d", err, calls)
	}
	assertStoredDraftUnchanged(t, repository, original)
}
