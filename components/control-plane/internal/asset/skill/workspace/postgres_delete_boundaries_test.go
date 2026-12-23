package skillworkspace_test

import (
	"context"
	"encoding/base64"
	"errors"
	"reflect"
	"testing"
	"time"

	registry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	skillworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/workspace"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func postgresDeleteFixture(t *testing.T) (*skillworkspace.Service, *registry.Registry, *skillworkspace.PostgresRepository, identity.Principal, skillworkspace.Draft) {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	metadata, err := registry.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = metadata.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	repository := skillworkspace.NewPostgresRepository(pool)
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	capabilities, err := registry.New(metadata, &skillMemoryBlobs{content: map[string][]byte{}})
	if err != nil {
		t.Fatal(err)
	}
	service, err := skillworkspace.New(repository, capabilities)
	if err != nil {
		t.Fatal(err)
	}
	author := identity.Principal{SubjectID: "author", Memberships: []identity.Membership{{WorkspaceID: "team", Role: identity.WorkspaceMember}}}
	value := createSavedSkill(t, service, author)
	return service, capabilities, repository, author, value
}

func TestPostgresDeleteWithRejectsMissingAndStaleCASBeforeExternalDelete(t *testing.T) {
	service, capabilities, repository, author, original := postgresDeleteFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	changed, err := service.SaveFile(ctx, author, skillworkspace.SaveFileRequest{WorkspaceID: "team", CapabilityID: original.ID, Path: "notes.md", DataBase64: base64.StdEncoding.EncodeToString([]byte("Human edits after delete was requested")), ExpectedRevision: original.Revision})
	if err != nil {
		t.Fatal(err)
	}
	before := resolveSavedSkill(t, capabilities, author, "team")
	calls := 0
	remove := func(skillworkspace.Draft) error {
		calls++
		return nil
	}
	if err = repository.DeleteWith(ctx, "missing-skill", original.Revision, remove); !errors.Is(err, skillworkspace.ErrNotFound) || calls != 0 {
		t.Fatalf("missing row = %v, external delete calls = %d", err, calls)
	}
	// Call the PostgreSQL repository directly so Service.Delete's earlier CAS cannot mask the row-lock check.
	err = repository.DeleteWith(ctx, original.ID, original.Revision, remove)
	if !errors.Is(err, skillworkspace.ErrRevisionConflict) || calls != 0 {
		t.Fatalf("stale row-lock CAS = %v, external delete calls = %d", err, calls)
	}
	retained, err := repository.Load(ctx, original.ID)
	if err != nil || !reflect.DeepEqual(retained, changed) {
		t.Fatalf("stale delete lost current tree = %#v, %v", retained, err)
	}
	if current := resolveSavedSkill(t, capabilities, author, "team"); current != before {
		t.Fatal("stale delete changed the current runtime snapshot")
	}
	if err = service.Delete(ctx, author, skillworkspace.DeleteRequest{WorkspaceID: "team", CapabilityID: original.ID, ExpectedRevision: changed.Revision}); err != nil {
		t.Fatalf("matching revision could not delete after stale transaction rolled back: %v", err)
	}
	if _, err = repository.Load(ctx, original.ID); !errors.Is(err, skillworkspace.ErrNotFound) {
		t.Fatalf("successful retry left draft = %v", err)
	}
}

func TestPostgresDeleteCallbackFailureRollsBackTreeAndAllowsRetry(t *testing.T) {
	service, capabilities, repository, author, original := postgresDeleteFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	before := resolveSavedSkill(t, capabilities, author, "team")
	failure := errors.New("registry delete unavailable")
	fault := &unavailableSkillRegistry{Service: capabilities, current: capabilities, deleteErr: failure}
	skillworkspace.SetServiceRegistry(service, fault)
	err := service.Delete(ctx, author, skillworkspace.DeleteRequest{WorkspaceID: "team", CapabilityID: original.ID, ExpectedRevision: original.Revision})
	if !errors.Is(err, failure) {
		t.Fatalf("external delete failure = %v", err)
	}
	retained, err := repository.Load(ctx, original.ID)
	if err != nil || !reflect.DeepEqual(retained, original) {
		t.Fatalf("callback failure did not preserve committed tree = %#v, %v", retained, err)
	}
	if current := resolveSavedSkill(t, capabilities, author, "team"); current != before {
		t.Fatal("callback failure changed the usable runtime snapshot")
	}
	fault.deleteErr = nil
	// The original CAS succeeds after rollback, proving the failed transaction released its lock and preserved revision.
	if err = service.Delete(ctx, author, skillworkspace.DeleteRequest{WorkspaceID: "team", CapabilityID: original.ID, ExpectedRevision: original.Revision}); err != nil {
		t.Fatalf("retry after registry recovery = %v", err)
	}
	if _, err = repository.Load(ctx, original.ID); !errors.Is(err, skillworkspace.ErrNotFound) {
		t.Fatalf("successful retry left draft = %v", err)
	}
	if _, err = capabilities.GetReleaseBundle(ctx, author, registry.ReleaseBundleRequest{WorkspaceID: "team", CapabilityID: original.ID, Version: before.Version}); err != nil {
		t.Fatalf("retry destroyed historical runtime bundle: %v", err)
	}
}
