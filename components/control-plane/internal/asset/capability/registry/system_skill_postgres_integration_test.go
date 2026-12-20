package capabilityregistry

import (
	"errors"
	"sync"
	"testing"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresSystemSkillSettingCASAndReleaseResolution(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	metadata, err := NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	blobs, err := NewFileBlobStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	registry, err := New(metadata, blobs)
	if err != nil {
		t.Fatal(err)
	}
	admin := platformAdmin()
	member := identity.Principal{SubjectID: "member", WorkspaceIDs: []string{"engineering"}}
	publishTestSkill(t, registry, admin, "system-postgres", "1.0.0")
	id := capability(t, registry, admin, "system-postgres").ID
	request := SystemSettingSaveRequest{CapabilityID: id, System: true, Enabled: true, ExpectedRevision: 0}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, saveErr := registry.SaveSystemSetting(t.Context(), admin, request)
			results <- saveErr
		}()
	}
	wg.Wait()
	close(results)
	succeeded, conflicted := 0, 0
	for result := range results {
		switch {
		case result == nil:
			succeeded++
		case errors.Is(result, ErrRevisionConflict):
			conflicted++
		default:
			t.Fatalf("save error = %v", result)
		}
	}
	if succeeded != 1 || conflicted != 1 {
		t.Fatalf("CAS results: success=%d conflict=%d", succeeded, conflicted)
	}
	setting, err := registry.GetSystemSetting(t.Context(), member, id)
	if err != nil || !setting.System || !setting.Enabled || setting.Revision != 1 || setting.UpdatedAt == nil {
		t.Fatalf("persisted setting = %#v, %v", setting, err)
	}
	resolved, err := registry.ResolveSystemSkills(t.Context(), member, "engineering")
	if err != nil || len(resolved) != 1 || resolved[0].Version != "1.0.0" || resolved[0].Description != "Test Skill" {
		t.Fatalf("resolved = %#v, %v", resolved, err)
	}
	if _, err := registry.SaveSystemSetting(t.Context(), admin, SystemSettingSaveRequest{CapabilityID: id, System: false, Enabled: false, ExpectedRevision: setting.Revision}); err != nil {
		t.Fatal(err)
	}
	if resolved, err := registry.ResolveSystemSkills(t.Context(), member, "engineering"); err != nil || len(resolved) != 0 {
		t.Fatalf("disabled resolve = %#v, %v", resolved, err)
	}
}
