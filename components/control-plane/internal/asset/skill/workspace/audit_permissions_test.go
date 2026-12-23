package skillworkspace_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	registry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	skillworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/workspace"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/skillworkspacetest"
)

func skillMember(subject, workspace string, role identity.WorkspaceRole) identity.Principal {
	return identity.Principal{SubjectID: subject, Memberships: []identity.Membership{{WorkspaceID: workspace, Role: role}}}
}

func assertSkillAudit(t *testing.T, value skillworkspace.Draft, original skillworkspace.Draft, editor string, clock time.Time) {
	t.Helper()
	if value.OwnerUserID != original.OwnerUserID || value.CreatedAt != original.CreatedAt || value.UpdatedBy != editor || value.UpdatedAt != clock {
		t.Fatalf("draft audit = %#v; original = %#v", value, original)
	}
	var reloaded skillworkspace.Draft
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &reloaded); err != nil || !reflect.DeepEqual(value, reloaded) {
		t.Fatalf("JSON audit roundtrip = %#v, %v", reloaded, err)
	}
}

func TestSkillAllSavePathsKeepAuthorAndRecordEditor(t *testing.T) {
	service, capabilities, _, author := savedSkillService(t)
	clock := time.Date(2026, 11, 7, 1, 0, 0, 0, time.UTC)
	skillworkspace.SetServiceNow(service, func() time.Time { return clock })
	original := createSavedSkill(t, service, author)
	assertSkillAudit(t, original, original, author.SubjectID, clock)
	editor := skillMember("editor", "team", identity.WorkspaceMember)
	clock = clock.Add(time.Hour)
	value, err := service.SaveFile(t.Context(), editor, skillworkspace.SaveFileRequest{WorkspaceID: "team", CapabilityID: original.ID, Path: "notes.md", DataBase64: base64.StdEncoding.EncodeToString([]byte("Member edits")), ExpectedRevision: original.Revision})
	if err != nil {
		t.Fatal(err)
	}
	assertSkillAudit(t, value, original, editor.SubjectID, clock)
	clock = clock.Add(time.Hour)
	value, err = service.DeleteFile(t.Context(), editor, skillworkspace.DeleteFileRequest{WorkspaceID: "team", CapabilityID: value.ID, Path: "notes.md", ExpectedRevision: value.Revision})
	if err != nil {
		t.Fatal(err)
	}
	assertSkillAudit(t, value, original, editor.SubjectID, clock)
	clock = clock.Add(time.Hour)
	value, err = service.Save(t.Context(), editor, skillworkspace.SaveRequest{WorkspaceID: "team", CapabilityID: value.ID, Scope: registry.ScopePublic, ExpectedRevision: value.Revision})
	if err != nil {
		t.Fatal(err)
	}
	assertSkillAudit(t, value, original, editor.SubjectID, clock)
	clock = clock.Add(time.Hour)
	value, err = service.SaveFiles(t.Context(), editor, skillworkspace.SaveFilesRequest{WorkspaceID: "team", CapabilityID: value.ID, Scope: value.Scope, Name: value.Name, DisplayName: "Edited tree", Owner: "Forged display owner", Files: value.Files, ExpectedRevision: value.Revision})
	if err != nil {
		t.Fatal(err)
	}
	assertSkillAudit(t, value, original, editor.SubjectID, clock)
	clock = clock.Add(time.Hour)
	value, err = service.UploadZIP(t.Context(), editor, skillworkspace.UploadZIPRequest{Scope: value.Scope, WorkspaceID: "team", Name: value.Name, DisplayName: value.DisplayName, Owner: "Another display owner", Filename: "review.zip", ArchiveBase64: base64.StdEncoding.EncodeToString(testSkillZIP(t, value.Name))})
	if err != nil {
		t.Fatal(err)
	}
	assertSkillAudit(t, value, original, editor.SubjectID, clock)
	values, err := service.List(t.Context(), editor, skillworkspace.ListRequest{WorkspaceID: "team"})
	if err != nil || len(values) != 1 || values[0].CreatedAt != original.CreatedAt || values[0].UpdatedBy != editor.SubjectID || values[0].UpdatedAt != clock {
		t.Fatalf("summary audit = %#v, %v", values, err)
	}
	current, err := capabilities.GetManaged(t.Context(), editor, value.Scope, "team", registry.KindSkill, value.Name)
	if err != nil || current.OwnerUserID != original.OwnerUserID || current.CreatedAt != original.CreatedAt || current.UpdatedBy != editor.SubjectID {
		t.Fatalf("runtime audit = %#v, %v", current, err)
	}
	if err = service.Delete(t.Context(), editor, skillworkspace.DeleteRequest{WorkspaceID: "team", CapabilityID: value.ID, ExpectedRevision: value.Revision}); !errors.Is(err, skillworkspace.ErrForbidden) {
		t.Fatalf("editor delete = %v", err)
	}
	if err = service.Unpublish(t.Context(), editor, skillworkspace.UnpublishRequest{Scope: value.Scope, WorkspaceID: "team", Name: value.Name, ExpectedTagRevision: current.TagRevision}); !errors.Is(err, registry.ErrForbidden) {
		t.Fatalf("editor unpublish = %v", err)
	}
}

func TestSkillImportWithoutDraftPreservesPublishedOrigin(t *testing.T) {
	for _, completeTree := range []bool{false, true} {
		t.Run(map[bool]string{false: "zip", true: "tree"}[completeTree], func(t *testing.T) {
			service, capabilities, repository, author := savedSkillService(t)
			original := createSavedSkill(t, service, author)
			current, err := service.Save(t.Context(), author, skillworkspace.SaveRequest{WorkspaceID: "team", CapabilityID: original.ID, Scope: original.Scope, ExpectedRevision: original.Revision})
			if err != nil {
				t.Fatal(err)
			}
			if err = repository.Delete(t.Context(), current.ID, current.Revision); err != nil {
				t.Fatal(err)
			}
			editor := skillMember("editor", "team", identity.WorkspaceMember)
			var imported skillworkspace.Draft
			if completeTree {
				imported, err = service.SaveFiles(t.Context(), editor, skillworkspace.SaveFilesRequest{WorkspaceID: "team", CapabilityID: original.ID, Scope: registry.ScopePublic, Name: original.Name, DisplayName: original.DisplayName, Owner: "Editor display owner", Files: original.Files})
			} else {
				imported, err = service.UploadZIP(t.Context(), editor, skillworkspace.UploadZIPRequest{WorkspaceID: "team", Scope: registry.ScopePublic, Name: original.Name, DisplayName: original.DisplayName, Owner: "Editor display owner", ArchiveBase64: base64.StdEncoding.EncodeToString(testSkillZIP(t, original.Name))})
			}
			if err != nil || imported.OwnerUserID != author.SubjectID || imported.CreatedAt != original.CreatedAt || imported.UpdatedBy != editor.SubjectID || imported.RuntimeRevision <= current.RuntimeRevision {
				t.Fatalf("import origin = %#v, %v", imported, err)
			}
			published, err := capabilities.GetManaged(t.Context(), editor, imported.Scope, "team", registry.KindSkill, imported.Name)
			if err != nil || published.OwnerUserID != author.SubjectID || published.UpdatedBy != editor.SubjectID || published.ID != original.ID {
				t.Fatalf("imported runtime = %#v, %v", published, err)
			}
		})
	}
}

func TestSkillLegacyUnknownAuthorCanEditButOnlyAdminsDelete(t *testing.T) {
	for _, actor := range []identity.Principal{skillMember("admin", "team", identity.WorkspaceAdmin), {SubjectID: "platform", PlatformRole: identity.PlatformRoleAdmin}} {
		t.Run(actor.SubjectID, func(t *testing.T) {
			repository := skillworkspacetest.NewMemoryRepository()
			service, err := skillworkspace.New(repository)
			if err != nil {
				t.Fatal(err)
			}
			legacy, err := repository.Store(t.Context(), skillworkspace.Draft{ID: "legacy", Scope: registry.ScopeWorkspace, WorkspaceID: "team", Name: "review", Files: []skillworkspace.File{{Path: "SKILL.md", Mode: 0644, Data: []byte("---\nname: review\ndescription: Review\n---\nBody")}}}, 0)
			if err != nil {
				t.Fatal(err)
			}
			member := skillMember("member", "team", identity.WorkspaceMember)
			value, err := service.SaveFile(t.Context(), member, skillworkspace.SaveFileRequest{WorkspaceID: "team", CapabilityID: legacy.ID, Path: "notes.md", DataBase64: base64.StdEncoding.EncodeToString([]byte("Edit")), ExpectedRevision: legacy.Revision})
			if err != nil || value.OwnerUserID != "" || !value.CreatedAt.IsZero() || value.UpdatedBy != member.SubjectID {
				t.Fatalf("unknown author = %#v, %v", value, err)
			}
			deletion := skillworkspace.DeleteRequest{WorkspaceID: "team", CapabilityID: value.ID, ExpectedRevision: value.Revision}
			if err = service.Delete(t.Context(), member, deletion); !errors.Is(err, skillworkspace.ErrForbidden) {
				t.Fatalf("member delete unknown author = %v", err)
			}
			if err = service.Delete(t.Context(), actor, deletion); err != nil {
				t.Fatalf("admin delete = %v", err)
			}
		})
	}
}

func TestSkillViewerAndForeignWritesLeaveAuditUntouched(t *testing.T) {
	service, _, repository, author := savedSkillService(t)
	original := createSavedSkill(t, service, author)
	for _, actor := range []identity.Principal{skillMember("viewer", "team", identity.WorkspaceViewer), skillMember("foreign", "other", identity.WorkspaceAdmin)} {
		if _, err := service.SaveFile(t.Context(), actor, skillworkspace.SaveFileRequest{WorkspaceID: "team", CapabilityID: original.ID, Path: "notes.md", ExpectedRevision: original.Revision}); !errors.Is(err, skillworkspace.ErrForbidden) {
			t.Fatalf("%s file save = %v", actor.SubjectID, err)
		}
		if _, err := service.UploadZIP(t.Context(), actor, skillworkspace.UploadZIPRequest{Scope: original.Scope, WorkspaceID: "team", Name: original.Name, DisplayName: original.DisplayName, Owner: original.Owner, ArchiveBase64: base64.StdEncoding.EncodeToString(testSkillZIP(t, original.Name))}); !errors.Is(err, skillworkspace.ErrForbidden) {
			t.Fatalf("%s upload = %v", actor.SubjectID, err)
		}
	}
	retained, err := repository.Load(t.Context(), original.ID)
	if err != nil || !reflect.DeepEqual(retained, original) {
		t.Fatalf("rejected writes changed audit = %#v, %v", retained, err)
	}
}

func checkRuntimeConflictAudit(t *testing.T, service *skillworkspace.Service, capabilities *registry.Registry, repository skillworkspace.Repository, author identity.Principal, original skillworkspace.Draft) {
	t.Helper()
	member := skillMember("editor", "team", identity.WorkspaceMember)
	skillworkspace.SetServiceRegistry(service, &unavailableSkillRegistry{Service: capabilities, current: capabilities, saveErr: registry.ErrRevisionConflict})
	_, err := service.SaveFile(t.Context(), member, skillworkspace.SaveFileRequest{WorkspaceID: "team", CapabilityID: original.ID, Path: "notes.md", DataBase64: base64.StdEncoding.EncodeToString([]byte("Rejected edit")), ExpectedRevision: original.Revision})
	if !errors.Is(err, registry.ErrRevisionConflict) {
		t.Fatalf("runtime CAS = %v", err)
	}
	retained, err := repository.Load(t.Context(), original.ID)
	if err != nil || !reflect.DeepEqual(retained, original) {
		t.Fatalf("runtime CAS left content/audit = %#v, %v", retained, err)
	}
	skillworkspace.SetServiceRegistry(service, capabilities)
	_, err = capabilities.SaveCurrent(t.Context(), author, registry.SaveCurrentRequest{CapabilityID: original.ID, Scope: original.Scope, WorkspaceID: "team", OwnerUserID: original.OwnerUserID, Name: original.Name, DisplayName: original.DisplayName, Owner: original.Owner, Revision: original.RuntimeRevision + 10, Files: skillworkspace.BundleFiles(original.Files)})
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.Save(t.Context(), member, skillworkspace.SaveRequest{WorkspaceID: "team", CapabilityID: original.ID, Scope: original.Scope, ExpectedRevision: original.Revision})
	if !errors.Is(err, registry.ErrRevisionConflict) {
		t.Fatalf("real stale runtime CAS = %v", err)
	}
	retained, err = repository.Load(t.Context(), original.ID)
	if err != nil || !reflect.DeepEqual(retained, original) {
		t.Fatalf("real runtime CAS changed audit = %#v, %v", retained, err)
	}
}

func TestSkillRuntimeConflictDoesNotPersistAudit(t *testing.T) {
	service, capabilities, repository, author := savedSkillService(t)
	original := createSavedSkill(t, service, author)
	checkRuntimeConflictAudit(t, service, capabilities, repository, author, original)
}

func TestPostgresSkillRuntimeConflictRollsBackAudit(t *testing.T) {
	service, capabilities, repository, author, original := postgresDeleteFixture(t)
	checkRuntimeConflictAudit(t, service, capabilities, repository, author, original)
}

func TestPostgresSkillAuditSurvivesReloadAndRejectsStaleCAS(t *testing.T) {
	service, capabilities, repository, author, original := postgresDeleteFixture(t)
	editor := skillMember("editor", "team", identity.WorkspaceMember)
	clock := time.Date(2026, 11, 7, 3, 0, 0, 0, time.UTC)
	skillworkspace.SetServiceNow(service, func() time.Time { return clock })
	value, err := service.SaveFile(t.Context(), editor, skillworkspace.SaveFileRequest{WorkspaceID: "team", CapabilityID: original.ID, Path: "notes.md", DataBase64: base64.StdEncoding.EncodeToString([]byte("Persisted edit")), ExpectedRevision: original.Revision})
	if err != nil {
		t.Fatal(err)
	}
	assertSkillAudit(t, value, original, editor.SubjectID, clock)
	if _, err = service.Save(t.Context(), author, skillworkspace.SaveRequest{WorkspaceID: "team", CapabilityID: value.ID, Scope: original.Scope, ExpectedRevision: original.Revision}); !errors.Is(err, skillworkspace.ErrRevisionConflict) {
		t.Fatalf("stale draft CAS = %v", err)
	}
	reloaded, err := skillworkspace.New(skillworkspace.NewPostgresRepository(skillworkspace.PostgresPool(repository)), capabilities)
	if err != nil {
		t.Fatal(err)
	}
	retained, err := reloaded.Get(t.Context(), editor, skillworkspace.GetRequest{WorkspaceID: "team", CapabilityID: value.ID})
	if err != nil || !reflect.DeepEqual(retained, value) {
		t.Fatalf("reloaded audit = %#v, %v", retained, err)
	}
	current, err := capabilities.GetManaged(t.Context(), editor, value.Scope, "team", registry.KindSkill, value.Name)
	if err != nil || current.OwnerUserID != author.SubjectID || current.UpdatedBy != editor.SubjectID || !current.CreatedAt.Equal(original.CreatedAt.Truncate(time.Microsecond)) || current.UpdatedAt.IsZero() {
		t.Fatalf("runtime audit = %#v, %v", current, err)
	}
}

type unknownAuthorRegistry struct{ registry.Service }

func (r unknownAuthorRegistry) GetManaged(ctx context.Context, p identity.Principal, scope registry.Scope, workspaceID string, kind registry.Kind, name string) (registry.Capability, error) {
	value, err := r.Service.GetManaged(ctx, p, scope, workspaceID, kind, name)
	value.OwnerUserID, value.CreatedAt = "", time.Time{}
	return value, err
}

func TestSkillRestorePreservesOriginalOrUnknownAuthor(t *testing.T) {
	for _, unknown := range []bool{false, true} {
		t.Run(map[bool]string{false: "known", true: "unknown"}[unknown], func(t *testing.T) {
			service, capabilities, repository, author := savedSkillService(t)
			original := createSavedSkill(t, service, author)
			if err := repository.Delete(t.Context(), original.ID, original.Revision); err != nil {
				t.Fatal(err)
			}
			if unknown {
				skillworkspace.SetServiceRegistry(service, unknownAuthorRegistry{Service: capabilities})
			}
			editor := skillMember("editor", "team", identity.WorkspaceMember)
			clock := time.Date(2026, 11, 8, 1, 0, 0, 0, time.UTC)
			skillworkspace.SetServiceNow(service, func() time.Time { return clock })
			restored, err := service.Restore(t.Context(), editor, skillworkspace.RestoreRequest{Scope: original.Scope, WorkspaceID: "team", Name: original.Name})
			if err != nil {
				t.Fatal(err)
			}
			if unknown {
				original.OwnerUserID, original.CreatedAt = "", time.Time{}
			}
			assertSkillAudit(t, restored, original, editor.SubjectID, clock)
			if _, err = service.Restore(t.Context(), editor, skillworkspace.RestoreRequest{Scope: original.Scope, WorkspaceID: "team", Name: original.Name}); !errors.Is(err, skillworkspace.ErrRevisionConflict) {
				t.Fatalf("repeat restore = %v", err)
			}
			retained, err := repository.Load(t.Context(), original.ID)
			if err != nil || !reflect.DeepEqual(retained, restored) {
				t.Fatalf("failed restore changed audit = %#v, %v", retained, err)
			}
		})
	}
}

func TestSkillCreationIgnoresClientAuditIdentity(t *testing.T) {
	service, _, _, author := savedSkillService(t)
	var request skillworkspace.CreateRequest
	if err := json.Unmarshal([]byte(`{"scope":"workspace_private","workspaceId":"team","name":"review","displayName":"Review","owner":"Display owner","ownerUserId":"victim","updatedBy":"victim","createdAt":"2000-01-01T00:00:00Z"}`), &request); err != nil {
		t.Fatal(err)
	}
	created, err := service.Create(t.Context(), author, request)
	if err != nil || created.OwnerUserID != author.SubjectID || created.UpdatedBy != author.SubjectID || created.CreatedAt.Year() == 2000 {
		t.Fatalf("client audit spoof = %#v, %v", created, err)
	}
}
