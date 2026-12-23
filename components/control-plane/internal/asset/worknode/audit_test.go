package stageregistry

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func auditPrincipal(subject string, role identity.WorkspaceRole) identity.Principal {
	return identity.Principal{SubjectID: subject, Memberships: []identity.Membership{{WorkspaceID: "audit-space", Role: role}}}
}

func TestMemoryResourceAuditAndPermissions(t *testing.T) {
	checkResourceAudit(t, NewMemory())
}

func checkResourceAudit(t *testing.T, service Service) {
	t.Helper()
	owner := identity.WithPrincipal(t.Context(), auditPrincipal("creator", identity.WorkspaceMember))
	editor := identity.WithPrincipal(t.Context(), auditPrincipal("editor", identity.WorkspaceMember))
	request := SaveDraftRequest{WorkspaceID: "audit-space", Name: "audited", Spec: Spec{Title: "Review", Model: "task-default", Prompt: "Review", UnitGate: "contract-check"}, SaveCurrent: true}
	created, err := service.SaveDraft(owner, request)
	if err != nil {
		t.Fatal(err)
	}
	if created.CreatedBy != "creator" || created.UpdatedBy != "creator" || created.CreatedAt == "" || created.UpdatedAt == "" {
		t.Fatalf("creation audit: %#v", created)
	}
	request.ExpectedRevision = created.Draft.Revision
	request.Spec.Title = "Edited by another member"
	edited, err := service.SaveDraft(editor, request)
	if err != nil {
		t.Fatal(err)
	}
	if edited.CreatedBy != "creator" || edited.CreatedAt != created.CreatedAt || edited.UpdatedBy != "editor" || edited.UpdatedAt == created.UpdatedAt {
		t.Fatalf("edit audit: %#v", edited)
	}
	if _, err = time.Parse(time.RFC3339Nano, edited.UpdatedAt); err != nil {
		t.Fatal(err)
	}
	if _, err = service.SaveDraft(owner, request); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale save: %v", err)
	}
	values, err := service.List(owner, request.WorkspaceID)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range values {
		if value.Name == request.Name && value.UpdatedBy != "editor" {
			t.Fatalf("stale save changed audit: %#v", value)
		}
	}
	remove := DeleteRequest{WorkspaceID: request.WorkspaceID, Name: request.Name, ExpectedDraftRev: edited.Draft.Revision, ExpectedTagRev: edited.TagRev}
	if err = service.Delete(editor, remove); !errors.Is(err, ErrForbidden) {
		t.Fatalf("non-author delete: %v", err)
	}
	stale := remove
	stale.ExpectedTagRev--
	if err = service.Delete(owner, stale); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale delete: %v", err)
	}
	if err = service.Delete(owner, remove); err != nil {
		t.Fatal(err)
	}
	checkDeleteRoles(t, service)
	checkLegacyAudit(t, service)
	checkLifecycleAudit(t, service)
}

func checkDeleteRoles(t *testing.T, service Service) {
	t.Helper()
	for _, tc := range []struct {
		name      string
		principal identity.Principal
		allowed   bool
	}{
		{"workspace-admin", auditPrincipal("admin", identity.WorkspaceAdmin), true},
		{"platform-admin", identity.Principal{SubjectID: "platform", PlatformRole: identity.PlatformRoleAdmin}, true},
		{"viewer-author", auditPrincipal("creator", identity.WorkspaceViewer), false},
		{"other-member", auditPrincipal("other", identity.WorkspaceMember), false},
		{"operations", identity.Principal{SubjectID: "ops", PlatformRole: identity.PlatformRoleOperations}, false},
		{"foreign-admin", identity.Principal{SubjectID: "foreign", Memberships: []identity.Membership{{WorkspaceID: "foreign", Role: identity.WorkspaceAdmin}}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			owner := identity.WithPrincipal(t.Context(), auditPrincipal("creator", identity.WorkspaceMember))
			created, err := service.SaveDraft(owner, SaveDraftRequest{WorkspaceID: "audit-space", Name: tc.name, Spec: Spec{Title: "Review", Model: "task-default", Prompt: "Review", UnitGate: "contract-check"}})
			if err != nil {
				t.Fatal(err)
			}
			ctx := identity.WithPrincipal(t.Context(), tc.principal)
			err = service.Delete(ctx, DeleteRequest{WorkspaceID: "audit-space", Name: tc.name, ExpectedDraftRev: created.Draft.Revision})
			if tc.allowed && err != nil {
				t.Fatal(err)
			}
			if !tc.allowed && !errors.Is(err, ErrForbidden) {
				t.Fatalf("delete should reject: %v", err)
			}
			if tc.principal.CanWriteWorkspace("audit-space") {
				return
			}
			_, err = service.SaveDraft(ctx, SaveDraftRequest{WorkspaceID: "audit-space", Name: "denied-" + tc.name, Spec: Spec{Title: "Review", Model: "task-default", Prompt: "Review", UnitGate: "contract-check"}})
			if !errors.Is(err, ErrForbidden) {
				t.Fatalf("write should reject: %v", err)
			}
		})
	}
}

func checkLegacyAudit(t *testing.T, service Service) {
	t.Helper()
	legacy, err := service.SaveDraft(t.Context(), SaveDraftRequest{WorkspaceID: "audit-space", Name: "legacy", Spec: Spec{Title: "Review", Model: "task-default", Prompt: "Review", UnitGate: "contract-check"}})
	if err != nil {
		t.Fatal(err)
	}
	editor := identity.WithPrincipal(t.Context(), auditPrincipal("editor", identity.WorkspaceMember))
	saved, err := service.SaveDraft(editor, SaveDraftRequest{WorkspaceID: "audit-space", Name: "legacy", ExpectedRevision: legacy.Draft.Revision, Spec: Spec{Title: "Review", Model: "task-default", Prompt: "Review", UnitGate: "contract-check"}})
	if err != nil {
		t.Fatal(err)
	}
	if saved.CreatedBy != "" || saved.CreatedAt != legacy.CreatedAt || saved.UpdatedBy != "editor" {
		t.Fatalf("legacy creation claimed: %#v", saved)
	}
	if err = service.DiscardDraft(editor, "audit-space", "legacy", saved.Draft.Revision); !errors.Is(err, ErrForbidden) {
		t.Fatalf("discard deleted an unknown-author definition: %v", err)
	}
	if err = service.Delete(editor, DeleteRequest{WorkspaceID: "audit-space", Name: "legacy", ExpectedDraftRev: saved.Draft.Revision}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("legacy delete: %v", err)
	}
	admin := identity.WithPrincipal(t.Context(), auditPrincipal("admin", identity.WorkspaceAdmin))
	if err = service.DiscardDraft(admin, "audit-space", "legacy", saved.Draft.Revision); err != nil {
		t.Fatal(err)
	}
}

func checkLifecycleAudit(t *testing.T, service Service) {
	t.Helper()
	owner := identity.WithPrincipal(t.Context(), auditPrincipal("creator", identity.WorkspaceMember))
	editor := identity.WithPrincipal(t.Context(), auditPrincipal("editor", identity.WorkspaceMember))
	created, err := service.SaveDraft(owner, SaveDraftRequest{WorkspaceID: "audit-space", Name: "lifecycle", Spec: Spec{Title: "Review", Model: "task-default", Prompt: "Review", UnitGate: "contract-check"}})
	if err != nil {
		t.Fatal(err)
	}
	published, err := service.Publish(editor, PublishRequest{WorkspaceID: "audit-space", Name: "lifecycle", ExpectedRevision: 1, Version: "1.0.0", Notes: "first", UpdateLatest: true})
	if err != nil {
		t.Fatal(err)
	}
	if published.CreatedBy != "creator" || published.CreatedAt != created.CreatedAt || published.UpdatedBy != "editor" {
		t.Fatalf("publish audit: %#v", published)
	}
	moved, err := service.MoveTag(owner, MoveTagRequest{WorkspaceID: "audit-space", Name: "lifecycle", Tag: "stable", Version: "1.0.0", ExpectedRevision: published.TagRev})
	if err != nil {
		t.Fatal(err)
	}
	if moved.UpdatedBy != "creator" || moved.UpdatedAt == published.UpdatedAt {
		t.Fatalf("move audit: %#v", moved)
	}
	saved, err := service.SaveDraft(owner, SaveDraftRequest{WorkspaceID: "audit-space", Name: "lifecycle", Spec: Spec{Title: "Review", Model: "task-default", Prompt: "Review", UnitGate: "contract-check"}})
	if err != nil {
		t.Fatal(err)
	}
	if err = service.DiscardDraft(editor, "audit-space", "lifecycle", saved.Draft.Revision); err != nil {
		t.Fatal(err)
	}
	values, err := service.List(owner, "audit-space")
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range values {
		if value.Name == "lifecycle" && (value.Draft != nil || value.UpdatedBy != "editor" || value.CreatedBy != "creator") {
			t.Fatalf("discard audit: %#v", value)
		}
	}
}

// 删除等待锁后必须基于锁内当前作者判权，即使替换后的修订号相同。
func TestMemoryDeleteAuthorCheckedUnderLock(t *testing.T) {
	registry := NewMemory()
	owner := identity.WithPrincipal(t.Context(), auditPrincipal("creator", identity.WorkspaceMember))
	saved, err := registry.SaveDraft(owner, SaveDraftRequest{WorkspaceID: "audit-space", Name: "locked", Spec: Spec{Title: "Review", Model: "task-default", Prompt: "Review", UnitGate: "contract-check"}})
	if err != nil {
		t.Fatal(err)
	}
	registry.mu.Lock()
	done := make(chan error, 1)
	go func() {
		done <- registry.Delete(owner, DeleteRequest{WorkspaceID: "audit-space", Name: "locked", ExpectedDraftRev: saved.Draft.Revision})
	}()
	registry.workspaces["audit-space"]["locked"].CreatedBy = "replacement"
	registry.mu.Unlock()
	if err = <-done; !errors.Is(err, ErrForbidden) {
		t.Fatalf("delete used old author: %v", err)
	}
}

func TestResourceWriteDenialPreservesDefinition(t *testing.T) {
	for _, backend := range []struct {
		name string
		open func(*testing.T) Service
	}{
		{"memory", func(*testing.T) Service { return NewMemory() }},
		{"postgres", func(t *testing.T) Service { return auditPostgres(t) }},
	} {
		t.Run(backend.name, func(t *testing.T) {
			service := backend.open(t)
			owner := identity.WithPrincipal(t.Context(), auditPrincipal("creator", identity.WorkspaceMember))
			initial, err := service.SaveDraft(owner, SaveDraftRequest{WorkspaceID: "audit-space", Name: "write-denied", Spec: Spec{Title: "Review", Model: "task-default", Prompt: "Review", UnitGate: "contract-check"}, SaveCurrent: true})
			if err != nil {
				t.Fatal(err)
			}
			before := auditStoredDefinition(owner, t, service, initial.Name)
			for _, actor := range []struct {
				name      string
				principal identity.Principal
			}{
				{"viewer-author", auditPrincipal("creator", identity.WorkspaceViewer)},
				{"foreign-admin-author", identity.Principal{SubjectID: "creator", Memberships: []identity.Membership{{WorkspaceID: "foreign", Role: identity.WorkspaceAdmin}}}},
			} {
				t.Run(actor.name, func(t *testing.T) {
					denied := identity.WithPrincipal(t.Context(), actor.principal)
					for _, operation := range []struct {
						name string
						call func(context.Context) error
					}{
						{"discard-draft", func(ctx context.Context) error {
							return service.DiscardDraft(ctx, initial.WorkspaceID, initial.Name, initial.Draft.Revision)
						}},
						{"publish", func(ctx context.Context) error {
							_, err := service.Publish(ctx, PublishRequest{WorkspaceID: initial.WorkspaceID, Name: initial.Name, ExpectedRevision: initial.Draft.Revision, ExpectedTagRev: initial.TagRev, Version: "1.0.0", Notes: "must not publish", UpdateLatest: true})
							return err
						}},
						{"move-tag", func(ctx context.Context) error {
							_, err := service.MoveTag(ctx, MoveTagRequest{WorkspaceID: initial.WorkspaceID, Name: initial.Name, Tag: "stable", Version: initial.Tags["latest"], ExpectedRevision: initial.TagRev})
							return err
						}},
					} {
						t.Run(operation.name, func(t *testing.T) {
							if err := operation.call(denied); !errors.Is(err, ErrForbidden) {
								t.Fatalf("denied mutation returned %v, want ErrForbidden", err)
							}
							after := auditStoredDefinition(owner, t, service, initial.Name)
							if !reflect.DeepEqual(after, before) {
								t.Fatalf("denied mutation changed draft/releases/tags/audit:\nbefore=%#v\nafter=%#v", before, after)
							}
						})
					}
				})
			}
		})
	}
}

func auditStoredDefinition(ctx context.Context, t *testing.T, service Service, name string) Definition {
	t.Helper()
	definitions, err := service.List(ctx, "audit-space")
	if err != nil {
		t.Fatal(err)
	}
	for _, definition := range definitions {
		if definition.Name == name && definition.WorkspaceID == "audit-space" {
			return definition
		}
	}
	t.Fatalf("definition %q disappeared", name)
	return Definition{}
}
