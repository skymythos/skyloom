package skillworkspace

import (
	"encoding/base64"
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresSavedSkillVisibilityDeleteAndHistoryAcrossReload(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	metadata, err := capabilityregistry.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = metadata.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	repository := NewPostgresRepository(pool)
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	blobs, err := capabilityregistry.NewFileBlobStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	registry, err := capabilityregistry.New(metadata, blobs)
	if err != nil {
		t.Fatal(err)
	}
	service, err := New(repository, registry)
	if err != nil {
		t.Fatal(err)
	}
	name := "lifecycle-" + uuid.NewString()
	admin := identity.Principal{SubjectID: "admin", WorkspaceIDs: []string{"lifecycle-tests"}, Roles: []identity.Role{identity.RoleWorkspaceAdmin}}
	draft, err := service.Create(t.Context(), admin, CreateRequest{Scope: capabilityregistry.ScopeWorkspace, WorkspaceID: "lifecycle-tests", Name: name, DisplayName: "生命周期验证", Owner: "测试"})
	if err != nil {
		t.Fatal(err)
	}
	public, err := service.Save(t.Context(), admin, SaveRequest{WorkspaceID: "lifecycle-tests", CapabilityID: draft.ID, Scope: capabilityregistry.ScopePublic, ExpectedRevision: draft.Revision})
	if err != nil {
		t.Fatal(err)
	}
	// Re-running migrations must preserve scoped public resources on upgrades.
	if err = metadata.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	contents := []byte("---\nname: " + name + "\ndescription: Saved changes\n---\n\n# Saved\n")
	changed, err := service.SaveFile(t.Context(), admin, SaveFileRequest{WorkspaceID: "lifecycle-tests", CapabilityID: public.ID, Path: "SKILL.md", DataBase64: base64.StdEncoding.EncodeToString(contents), ExpectedRevision: public.Revision})
	if err != nil {
		t.Fatal(err)
	}
	reloadedRegistry, err := capabilityregistry.New(metadata, blobs)
	if err != nil {
		t.Fatal(err)
	}
	reloaded, err := New(NewPostgresRepository(pool), reloadedRegistry)
	if err != nil {
		t.Fatal(err)
	}
	retained, err := reloaded.Get(t.Context(), admin, GetRequest{WorkspaceID: "lifecycle-tests", CapabilityID: draft.ID})
	if err != nil || retained.Revision != changed.Revision || retained.Scope != capabilityregistry.ScopePublic || retained.WorkspaceID != "lifecycle-tests" || string(retained.Files[0].Data) != string(contents) {
		t.Fatalf("reloaded draft = %#v, %v", retained, err)
	}
	resolved, err := reloadedRegistry.Resolve(t.Context(), admin, capabilityregistry.ResolveRequest{WorkspaceID: "lifecycle-tests", References: []capabilityregistry.CapabilityReference{{Kind: capabilityregistry.KindSkill, Name: name, Version: "latest"}}})
	if err != nil || len(resolved.Locks) != 1 {
		t.Fatalf("resolve = %#v, %v", resolved, err)
	}
	if err = reloaded.Delete(t.Context(), admin, DeleteRequest{WorkspaceID: "lifecycle-tests", CapabilityID: draft.ID, ExpectedRevision: retained.Revision}); err != nil {
		t.Fatal(err)
	}
	_, err = reloadedRegistry.Resolve(t.Context(), admin, capabilityregistry.ResolveRequest{WorkspaceID: "lifecycle-tests", References: []capabilityregistry.CapabilityReference{{Kind: capabilityregistry.KindSkill, Name: name, Version: "latest"}}})
	if !errors.Is(err, capabilityregistry.ErrNotFound) {
		t.Fatalf("deleted resolution = %v", err)
	}
	bundle, err := reloadedRegistry.GetInstallableSkillBundle(t.Context(), admin, capabilityregistry.ReleaseBundleRequest{WorkspaceID: "lifecycle-tests", CapabilityID: draft.ID, Version: resolved.Locks[0].Version})
	if err != nil || bundle.SHA256 != resolved.Locks[0].SHA256 {
		t.Fatalf("historical runtime snapshot = %#v, %v", bundle, err)
	}
}
