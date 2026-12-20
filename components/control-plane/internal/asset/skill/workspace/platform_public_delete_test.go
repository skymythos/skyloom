package skillworkspace_test

import (
	"errors"
	"reflect"
	"testing"
	"time"

	registry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	skillworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/workspace"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/skillworkspacetest"
)

func platformPublicDraftFixture(t *testing.T) (*skillworkspace.Service, *skillworkspacetest.MemoryRepository, skillworkspace.Draft) {
	t.Helper()
	repository := skillworkspacetest.NewMemoryRepository()
	service, err := skillworkspace.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Date(2026, 11, 7, 1, 0, 0, 0, time.UTC)
	value, err := repository.Store(t.Context(), skillworkspace.Draft{ID: "public::skill:review", Scope: registry.ScopePublic, Name: "review", Owner: "Display owner", OwnerUserID: "author", CreatedAt: clock, UpdatedBy: "previous-editor", UpdatedAt: clock.Add(time.Hour), Files: []skillworkspace.File{{Path: "SKILL.md", Mode: 0644, Data: []byte("---\nname: review\ndescription: Review\n---\nBody")}}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	return service, repository, value
}

func TestDeletingPublicSkillWithoutMaintenanceWorkspaceRequiresPlatformAdmin(t *testing.T) {
	for _, test := range []struct {
		name    string
		actor   identity.Principal
		allowed bool
	}{
		{"author-member", skillMember("author", "team", identity.WorkspaceMember), false},
		{"other-member", skillMember("other", "team", identity.WorkspaceMember), false},
		{"workspace-admin", skillMember("workspace-admin", "team", identity.WorkspaceAdmin), false},
		{"author-viewer", skillMember("author", "team", identity.WorkspaceViewer), false},
		{"foreign-author", skillMember("author", "other", identity.WorkspaceAdmin), false},
		{"operations", identity.Principal{SubjectID: "operations", Roles: []identity.Role{identity.RolePlatformOperations}, Memberships: []identity.Membership{{WorkspaceID: "team", Role: identity.WorkspaceMember}}}, false},
		{"platform-admin", identity.Principal{SubjectID: "platform", PlatformRole: identity.PlatformRoleAdmin}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			service, repository, original := platformPublicDraftFixture(t)
			err := service.Delete(t.Context(), test.actor, skillworkspace.DeleteRequest{WorkspaceID: "team", CapabilityID: original.ID, ExpectedRevision: original.Revision})
			if test.allowed {
				if err != nil {
					t.Fatalf("allowed platform public draft deletion = %v", err)
				}
				if _, err = repository.Load(t.Context(), original.ID); !errors.Is(err, skillworkspace.ErrNotFound) {
					t.Fatalf("platform public draft deletion retained draft = %v", err)
				}
				return
			}
			if !errors.Is(err, skillworkspace.ErrForbidden) {
				t.Fatalf("unauthorized platform public draft deletion = %v", err)
			}
			assertStoredDraftUnchanged(t, repository, original)
		})
	}
}

func TestPlatformPublicSkillDeletionDecisionPreservesAudit(t *testing.T) {
	value := skillworkspace.Draft{ID: "public::skill:review", Scope: registry.ScopePublic, OwnerUserID: "author", UpdatedBy: "editor"}
	original := value
	for _, test := range []struct {
		actor   identity.Principal
		allowed bool
	}{
		{skillMember("author", "team", identity.WorkspaceMember), false},
		{skillMember("editor", "team", identity.WorkspaceMember), false},
		{skillMember("workspace-admin", "team", identity.WorkspaceAdmin), false},
		{identity.Principal{SubjectID: "platform", PlatformRole: identity.PlatformRoleAdmin}, true},
		{identity.Principal{SubjectID: "operations", Roles: []identity.Role{identity.RolePlatformOperations}}, false},
	} {
		if allowed := skillworkspace.CanDeleteDraft(test.actor, value); allowed != test.allowed {
			t.Fatalf("%s platform public draft deletion = %v", test.actor.SubjectID, allowed)
		}
	}
	if !reflect.DeepEqual(value, original) {
		t.Fatal("deletion decision claimed author or changed audit")
	}
}
