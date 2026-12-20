package capabilityregistry

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func capabilityMember(subject, workspace string, role identity.WorkspaceRole) identity.Principal {
	return identity.Principal{SubjectID: subject, Memberships: []identity.Membership{{WorkspaceID: workspace, Role: role}}}
}

func TestCapabilityAuditPreservesAuthorAndRejectsFailedEdits(t *testing.T) {
	for _, kind := range []Kind{KindMCP, KindSkill} {
		t.Run(string(kind), func(t *testing.T) {
			r := newTestRegistry(t)
			clock := time.Date(2026, 11, 7, 1, 0, 0, 0, time.UTC)
			r.now = func() time.Time { return clock }
			author := capabilityMember("author", "team", identity.WorkspaceMember)
			request := newMCPDraft(ScopeWorkspace, "team", "audit-tools", "1.0.0", 0)
			if kind == KindSkill {
				request = newSkillDraft(ScopeWorkspace, "team", "audit-tools", "1.0.0", 0)
			}
			created, err := r.SaveDraft(t.Context(), author, request)
			if err != nil || created.OwnerUserID != author.SubjectID || created.UpdatedBy != author.SubjectID || created.CreatedAt != clock || created.UpdatedAt != clock {
				t.Fatalf("creation audit = %#v, %v", created, err)
			}
			clock = clock.Add(time.Hour)
			editor := capabilityMember("editor", "team", identity.WorkspaceMember)
			request.ExpectedRevision = created.Draft.Revision
			edited, err := r.SaveDraft(t.Context(), editor, request)
			if err != nil || edited.OwnerUserID != author.SubjectID || edited.CreatedAt != created.CreatedAt || edited.UpdatedBy != editor.SubjectID || edited.UpdatedAt != clock || edited.Draft.UpdatedAt != clock {
				t.Fatalf("edit audit = %#v, %v", edited, err)
			}
			for _, actor := range []identity.Principal{editor, capabilityMember("viewer", "team", identity.WorkspaceViewer), capabilityMember("foreign", "other", identity.WorkspaceAdmin)} {
				if err = r.Delete(t.Context(), actor, DeleteRequest{Scope: ScopeWorkspace, WorkspaceID: "team", Kind: kind, Name: request.Name, ExpectedDraftRevision: edited.Draft.Revision}); !errors.Is(err, ErrForbidden) {
					t.Fatalf("%s delete = %v", actor.SubjectID, err)
				}
			}
			for _, actor := range []identity.Principal{capabilityMember("viewer", "team", identity.WorkspaceViewer), capabilityMember("foreign", "other", identity.WorkspaceAdmin)} {
				if _, err = r.SaveDraft(t.Context(), actor, request); !errors.Is(err, ErrForbidden) {
					t.Fatalf("%s edit = %v", actor.SubjectID, err)
				}
			}
			if _, err = r.SaveDraft(t.Context(), editor, request); !errors.Is(err, ErrRevisionConflict) {
				t.Fatalf("stale edit = %v", err)
			}
			request.ExpectedRevision = edited.Draft.Revision
			r.metadata = &currentFaultMetadata{MetadataRepository: r.metadata, storeErr: ErrRevisionConflict}
			if _, err = r.SaveDraft(t.Context(), editor, request); !errors.Is(err, ErrRevisionConflict) {
				t.Fatalf("repository CAS = %v", err)
			}
			stored, err := r.metadata.Load(t.Context(), created.ID)
			if err != nil || !reflect.DeepEqual(stored, edited) {
				t.Fatalf("rejected edits changed content or audit = %#v, %v", stored, err)
			}
		})
	}
}

func TestCapabilityLegacyAuthorStaysUnknownAndAdminsCanDelete(t *testing.T) {
	for _, actor := range []identity.Principal{capabilityMember("admin", "team", identity.WorkspaceAdmin), {SubjectID: "platform", PlatformRole: identity.PlatformRoleAdmin}} {
		t.Run(actor.SubjectID, func(t *testing.T) {
			r := newTestRegistry(t)
			member := capabilityMember("member", "team", identity.WorkspaceMember)
			request := newMCPDraft(ScopeWorkspace, "team", "legacy-tools", "1.0.0", 0)
			legacy, err := r.SaveDraft(t.Context(), member, request)
			if err != nil {
				t.Fatal(err)
			}
			legacy.OwnerUserID = ""
			if err = r.metadata.Store(t.Context(), legacy, ExpectedRevisions{}); err != nil {
				t.Fatal(err)
			}
			request.ExpectedRevision = legacy.Draft.Revision
			edited, err := r.SaveDraft(t.Context(), member, request)
			if err != nil || edited.OwnerUserID != "" || edited.UpdatedBy != member.SubjectID {
				t.Fatalf("unknown author edit = %#v, %v", edited, err)
			}
			deletion := DeleteRequest{Scope: ScopeWorkspace, WorkspaceID: "team", Kind: KindMCP, Name: request.Name, ExpectedDraftRevision: edited.Draft.Revision}
			if err = r.Delete(t.Context(), member, deletion); !errors.Is(err, ErrForbidden) {
				t.Fatalf("editor claimed unknown author deletion = %v", err)
			}
			if err = r.Delete(t.Context(), actor, deletion); err != nil {
				t.Fatalf("admin deletion = %v", err)
			}
		})
	}
}

func TestSaveCurrentTracksEditorButKeepsAuthorAndReplayAudit(t *testing.T) {
	r := newTestRegistry(t)
	clock := time.Date(2026, 11, 7, 1, 0, 0, 0, time.UTC)
	r.now = func() time.Time { return clock }
	request := currentBoundaryRequest()
	author := capabilityMember("author", "engineering", identity.WorkspaceMember)
	created, err := r.SaveCurrent(t.Context(), author, request)
	if err != nil {
		t.Fatal(err)
	}
	clock = clock.Add(time.Hour)
	request.Revision++
	request.OwnerUserID = "forged-author"
	editor := capabilityMember("editor", "engineering", identity.WorkspaceMember)
	edited, err := r.SaveCurrent(t.Context(), editor, request)
	if err != nil || edited.OwnerUserID != created.OwnerUserID || edited.CreatedAt != created.CreatedAt || edited.UpdatedBy != editor.SubjectID || edited.UpdatedAt != clock {
		t.Fatalf("current audit = %#v, %v", edited, err)
	}
	clock = clock.Add(time.Hour)
	replayed, err := r.SaveCurrent(t.Context(), author, request)
	if err != nil || !reflect.DeepEqual(replayed, edited) {
		t.Fatalf("replay rewrote audit = %#v, %v", replayed, err)
	}
	for _, actor := range []identity.Principal{capabilityMember("viewer", "engineering", identity.WorkspaceViewer), capabilityMember("foreign", "other", identity.WorkspaceMember)} {
		request.Revision++
		if _, err = r.SaveCurrent(t.Context(), actor, request); !errors.Is(err, ErrForbidden) {
			t.Fatalf("%s current save = %v", actor.SubjectID, err)
		}
	}
}

func TestCapabilityLifecycleAuditAndUnassignedPlatformAdmin(t *testing.T) {
	r := newTestRegistry(t)
	clock := time.Date(2026, 11, 7, 1, 0, 0, 0, time.UTC)
	r.now = func() time.Time { return clock }
	author := capabilityMember("author", "team", identity.WorkspaceMember)
	created, err := r.SaveDraft(t.Context(), author, newMCPDraft(ScopeWorkspace, "team", "lifecycle-audit", "1.0.0", 0))
	if err != nil {
		t.Fatal(err)
	}
	editor := capabilityMember("editor", "team", identity.WorkspaceMember)
	clock = clock.Add(time.Hour)
	published, err := r.Publish(t.Context(), editor, PublishRequest{Scope: created.Scope, WorkspaceID: "team", Kind: KindMCP, Name: created.Name, Version: "1.0.0", ExpectedRevision: created.Draft.Revision, UpdateLatest: true})
	if err != nil || published.UpdatedBy != editor.SubjectID || published.UpdatedAt != clock || published.OwnerUserID != author.SubjectID || published.CreatedAt != created.CreatedAt {
		t.Fatalf("publish audit = %#v, %v", published, err)
	}
	mutation := MutationRequest{Scope: created.Scope, WorkspaceID: "team", Kind: KindMCP, Name: created.Name, Version: "1.0.0", ExpectedTagRevision: published.TagRevision}
	if _, err = r.Yank(t.Context(), editor, mutation); !errors.Is(err, ErrForbidden) {
		t.Fatalf("editor yank = %v", err)
	}
	clock = clock.Add(time.Hour)
	deprecated, err := r.Deprecate(t.Context(), editor, mutation)
	if err != nil || deprecated.UpdatedBy != editor.SubjectID || deprecated.UpdatedAt != clock {
		t.Fatalf("deprecation audit = %#v, %v", deprecated, err)
	}
	platform := identity.Principal{SubjectID: "platform", PlatformRole: identity.PlatformRoleAdmin}
	clock = clock.Add(time.Hour)
	edited, err := r.SaveDraft(t.Context(), platform, newMCPDraft(ScopeWorkspace, "team", created.Name, "1.1.0", 0))
	if err != nil || edited.OwnerUserID != author.SubjectID || edited.CreatedAt != created.CreatedAt || edited.UpdatedBy != platform.SubjectID || edited.UpdatedAt != clock {
		t.Fatalf("unassigned platform edit = %#v, %v", edited, err)
	}
	clock = clock.Add(time.Hour)
	if err = r.Delete(t.Context(), author, DeleteRequest{Scope: created.Scope, WorkspaceID: "team", Kind: KindMCP, Name: created.Name, ExpectedDraftRevision: edited.Draft.Revision, ExpectedTagRevision: edited.TagRevision}); err != nil {
		t.Fatalf("original author delete = %v", err)
	}
	deleted, err := r.metadata.Load(t.Context(), created.ID)
	if err != nil || deleted.UpdatedBy != author.SubjectID || deleted.UpdatedAt != clock || deleted.OwnerUserID != author.SubjectID || deleted.CreatedAt != created.CreatedAt {
		t.Fatalf("delete audit = %#v, %v", deleted, err)
	}
}

func TestDeletingPublicCapabilityWithoutMaintenanceWorkspaceRequiresPlatformAdmin(t *testing.T) {
	value := Capability{ID: "public::skill:review", Scope: ScopePublic, OwnerUserID: "author", UpdatedBy: "editor"}
	for _, test := range []struct {
		actor   identity.Principal
		allowed bool
	}{
		{capabilityMember("author", "team", identity.WorkspaceMember), false},
		{capabilityMember("editor", "team", identity.WorkspaceMember), false},
		{capabilityMember("viewer", "team", identity.WorkspaceViewer), false},
		{capabilityMember("workspace-admin", "team", identity.WorkspaceAdmin), false},
		{identity.Principal{SubjectID: "platform", PlatformRole: identity.PlatformRoleAdmin}, true},
		{identity.Principal{SubjectID: "operations", Roles: []identity.Role{identity.RolePlatformOperations}}, false},
	} {
		if allowed := canDelete(test.actor, value); allowed != test.allowed {
			t.Fatalf("%s platform public capability deletion = %v", test.actor.SubjectID, allowed)
		}
	}
}

func TestCapabilityClientCannotSupplyAuditIdentity(t *testing.T) {
	r := newTestRegistry(t)
	request := newMCPDraft(ScopeWorkspace, "team", "client-tools", "1.0.0", 0)
	if err := json.Unmarshal([]byte(`{"ownerUserId":"victim","updatedBy":"victim","createdAt":"2000-01-01T00:00:00Z","updatedAt":"2000-01-01T00:00:00Z"}`), &request); err != nil {
		t.Fatal(err)
	}
	actor := capabilityMember("actor", "team", identity.WorkspaceMember)
	value, err := r.SaveDraft(t.Context(), actor, request)
	if err != nil || value.OwnerUserID != actor.SubjectID || value.UpdatedBy != actor.SubjectID || value.CreatedAt.Year() == 2000 {
		t.Fatalf("client audit spoof = %#v, %v", value, err)
	}
}

func TestPostgresCapabilityAuditUpgradeAndReload(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	repository, err := NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), "ALTER TABLE capability_registry_capabilities DROP COLUMN updated_by"); err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatalf("upgrade existing schema = %v", err)
	}
	r := newTestRegistry(t)
	r.metadata = repository
	author := capabilityMember("author", "team", identity.WorkspaceMember)
	request := newMCPDraft(ScopeWorkspace, "team", "pg-audit", "1.0.0", 0)
	created, err := r.SaveDraft(t.Context(), author, request)
	if err != nil {
		t.Fatal(err)
	}
	request.ExpectedRevision = created.Draft.Revision
	editor := capabilityMember("editor", "team", identity.WorkspaceMember)
	edited, err := r.SaveDraft(t.Context(), editor, request)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.SaveDraft(t.Context(), author, request); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale PostgreSQL edit = %v", err)
	}
	reloaded, err := repository.Load(t.Context(), created.ID)
	if err != nil || reloaded.OwnerUserID != author.SubjectID || reloaded.UpdatedBy != editor.SubjectID || !reloaded.CreatedAt.Equal(created.CreatedAt.Truncate(time.Microsecond)) || !reloaded.UpdatedAt.Equal(edited.UpdatedAt.Truncate(time.Microsecond)) {
		t.Fatalf("PostgreSQL reloaded audit = %#v, %v", reloaded, err)
	}
}
