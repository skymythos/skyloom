package capabilityregistry

import (
	"context"
	"errors"
	"strings"
	"testing"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestSystemSkillSettingRequiresPublishedPublicSkillAndPlatformAdmin(t *testing.T) {
	registry := newTestRegistry(t)
	admin := platformAdmin()
	member := identity.Principal{SubjectID: "member", WorkspaceIDs: []string{"engineering"}}
	workspaceAdmin := identity.Principal{SubjectID: "workspace-admin", Roles: []identity.Role{identity.RoleWorkspaceAdmin}, WorkspaceIDs: []string{"engineering"}}
	request := SystemSettingSaveRequest{CapabilityID: "public::skill:review", System: true, Enabled: true, ExpectedRevision: 0}
	if _, err := registry.SaveSystemSetting(t.Context(), admin, request); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unpublished setting error = %v", err)
	}
	publishTestSkill(t, registry, admin, "review", "1.0.0")
	request.CapabilityID = capability(t, registry, admin, "review").ID
	if _, err := registry.SaveSystemSetting(t.Context(), member, request); !errors.Is(err, ErrForbidden) {
		t.Fatalf("member save error = %v", err)
	}
	if _, err := registry.SaveSystemSetting(t.Context(), workspaceAdmin, request); !errors.Is(err, ErrForbidden) {
		t.Fatalf("workspace admin save error = %v", err)
	}
	initial, err := registry.GetSystemSetting(t.Context(), member, request.CapabilityID)
	if err != nil || initial.System || initial.Enabled || initial.Revision != 0 || initial.UpdatedAt != nil {
		t.Fatalf("initial setting = %#v, %v", initial, err)
	}
	if _, err := registry.SaveSystemSetting(t.Context(), admin, SystemSettingSaveRequest{CapabilityID: request.CapabilityID, Enabled: true}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("enabled without System error = %v", err)
	}
	saved, err := registry.SaveSystemSetting(t.Context(), admin, request)
	if err != nil || !saved.System || !saved.Enabled || saved.Revision != 1 || saved.UpdatedAt == nil {
		t.Fatalf("saved setting = %#v, %v", saved, err)
	}
	if _, err := registry.SaveSystemSetting(t.Context(), admin, request); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale save error = %v", err)
	}
	if got, err := registry.GetSystemSetting(t.Context(), member, request.CapabilityID); err != nil || got.Revision != 1 {
		t.Fatalf("member read = %#v, %v", got, err)
	}

	private, err := registry.SaveDraft(t.Context(), workspaceAdmin, newSkillDraft(ScopeWorkspace, "engineering", "private", "1.0.0", 0))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Publish(t.Context(), workspaceAdmin, PublishRequest{Scope: ScopeWorkspace, WorkspaceID: "engineering", Kind: KindSkill, Name: "private", Version: "1.0.0", ExpectedRevision: private.Draft.Revision, UpdateLatest: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.SaveSystemSetting(t.Context(), admin, SystemSettingSaveRequest{CapabilityID: private.ID, System: true, Enabled: true}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("private System setting error = %v", err)
	}
	if _, err := registry.GetSystemSetting(t.Context(), member, private.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("private System read error = %v", err)
	}
}

func TestResolveSystemSkillsUsesExactPublishedBundleAndDisableAppliesNextResolution(t *testing.T) {
	registry := newTestRegistry(t)
	admin := platformAdmin()
	member := identity.Principal{SubjectID: "member", WorkspaceIDs: []string{"engineering"}}
	publishTestSkill(t, registry, admin, "review", "1.0.0")
	first := capability(t, registry, admin, "review")
	setting, err := registry.SaveSystemSetting(t.Context(), admin, SystemSettingSaveRequest{CapabilityID: first.ID, System: true, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := registry.ResolveSystemSkills(t.Context(), member, "engineering")
	if err != nil || len(resolved) != 1 || resolved[0].Version != "1.0.0" || resolved[0].SHA256 != first.Releases[0].SHA256 || resolved[0].Description != "Test Skill" || !strings.Contains(resolved[0].SkillMD, "# Skill") || len(resolved[0].Files) < 2 {
		t.Fatalf("resolved Skill = %#v, %v", resolved, err)
	}
	if _, err := registry.ResolveSystemSkills(t.Context(), member, "other"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("cross-workspace resolve error = %v", err)
	}
	draft, err := registry.SaveDraft(t.Context(), admin, newSkillDraft(ScopePublic, "", "review", "1.1.0", 0))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Publish(t.Context(), admin, PublishRequest{Scope: ScopePublic, Kind: KindSkill, Name: "review", Version: "1.1.0", ExpectedRevision: draft.Draft.Revision, ExpectedTagRevision: first.TagRevision, UpdateLatest: true}); err != nil {
		t.Fatal(err)
	}
	newResolution, err := registry.ResolveSystemSkills(t.Context(), member, "engineering")
	if err != nil || len(newResolution) != 1 || newResolution[0].Version != "1.1.0" || newResolution[0].SHA256 == resolved[0].SHA256 || resolved[0].Version != "1.0.0" {
		t.Fatalf("latest resolution = %#v, old = %#v, err = %v", newResolution, resolved, err)
	}
	if _, err := registry.SaveSystemSetting(t.Context(), admin, SystemSettingSaveRequest{CapabilityID: first.ID, System: true, Enabled: false, ExpectedRevision: setting.Revision}); err != nil {
		t.Fatal(err)
	}
	if disabled, err := registry.ResolveSystemSkills(context.Background(), member, "engineering"); err != nil || len(disabled) != 0 {
		t.Fatalf("disabled resolution = %#v, %v", disabled, err)
	}
}
