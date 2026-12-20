package skillworkspace_test

import (
	"context"
	"encoding/base64"
	"errors"
	"reflect"
	"testing"

	registry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	skillworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/workspace"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/skillworkspacetest"
)

type unavailableSkillRegistry struct {
	registry.Service
	current   *registry.Registry
	saveErr   error
	getErr    error
	deleteErr error
}

func (r *unavailableSkillRegistry) SaveCurrent(ctx context.Context, p identity.Principal, request registry.SaveCurrentRequest) (registry.Capability, error) {
	if r.saveErr != nil {
		return registry.Capability{}, r.saveErr
	}
	return r.current.SaveCurrent(ctx, p, request)
}

func (r *unavailableSkillRegistry) GetManaged(ctx context.Context, p identity.Principal, scope registry.Scope, workspaceID string, kind registry.Kind, name string) (registry.Capability, error) {
	if r.getErr != nil {
		return registry.Capability{}, r.getErr
	}
	return r.Service.GetManaged(ctx, p, scope, workspaceID, kind, name)
}

func (r *unavailableSkillRegistry) Delete(ctx context.Context, p identity.Principal, request registry.DeleteRequest) error {
	if r.deleteErr != nil {
		return r.deleteErr
	}
	return r.Service.Delete(ctx, p, request)
}

type committedSkillMetadata struct {
	registry.MetadataRepository
	failure error
}

func (m *committedSkillMetadata) Store(ctx context.Context, value registry.Capability, expected registry.ExpectedRevisions) error {
	if err := m.MetadataRepository.Store(ctx, value, expected); err != nil {
		return err
	}
	return m.failure
}

func TestSkillCommittedSnapshotRetainsTreeAndAuditAfterLostReceipt(t *testing.T) {
	for _, update := range []bool{false, true} {
		t.Run(map[bool]string{false: "create", true: "update"}[update], func(t *testing.T) {
			metadata := &committedSkillMetadata{MetadataRepository: registry.NewMemory()}
			capabilities, err := registry.New(metadata, &skillMemoryBlobs{content: map[string][]byte{}})
			if err != nil {
				t.Fatal(err)
			}
			repository := skillworkspacetest.NewMemoryRepository()
			service, err := skillworkspace.New(repository, capabilities)
			if err != nil {
				t.Fatal(err)
			}
			author := skillMember("author", "team", identity.WorkspaceMember)
			actor := author
			request := skillworkspace.SaveFilesRequest{WorkspaceID: "team", Scope: registry.ScopeWorkspace, Name: "review", DisplayName: "Review", Owner: author.SubjectID, Files: []skillworkspace.File{{Path: "SKILL.md", Mode: 0644, Data: []byte("---\nname: review\ndescription: Review\n---\nCommitted tree")}}}
			if update {
				original := createSavedSkill(t, service, author)
				request.CapabilityID, request.ExpectedRevision = original.ID, original.Revision
				actor = skillMember("editor", "team", identity.WorkspaceMember)
			}
			metadata.failure = registry.ErrRevisionConflict
			saved, err := service.SaveFiles(t.Context(), actor, request)
			if err != nil || saved.Revision != request.ExpectedRevision+1 || saved.OwnerUserID != author.SubjectID || saved.UpdatedBy != actor.SubjectID {
				t.Fatalf("lost receipt rolled back committed tree/audit = %#v, %v", saved, err)
			}
			retained, err := repository.Load(t.Context(), saved.ID)
			if err != nil || !reflect.DeepEqual(saved, retained) {
				t.Fatalf("committed authoritative tree missing = %#v, %v", retained, err)
			}
			current, err := capabilities.GetManaged(t.Context(), actor, saved.Scope, "team", registry.KindSkill, saved.Name)
			if err != nil || current.SourceRevision != saved.RuntimeRevision || current.UpdatedBy != saved.UpdatedBy || current.OwnerUserID != saved.OwnerUserID || current.Releases[0].SHA256 != saved.Validation.SHA256 {
				t.Fatalf("committed tree/runtime diverged = %#v, %v", current, err)
			}
		})
	}
}

func TestFinalSkillSaveFailurePreservesEditableTreeAndLastRuntimeUntilRetry(t *testing.T) {
	for _, completeTree := range []bool{false, true} {
		t.Run(map[bool]string{false: "save", true: "save-files"}[completeTree], func(t *testing.T) {
			service, capabilities, _, author := savedSkillService(t)
			original := createSavedSkill(t, service, author)
			before := resolveSavedSkill(t, capabilities, author, "team")
			failure := errors.New("registry storage offline")
			fault := &unavailableSkillRegistry{Service: capabilities, current: capabilities, saveErr: failure}
			skillworkspace.SetServiceRegistry(service, fault)
			if completeTree {
				files := append(original.Files, skillworkspace.File{Path: "notes.md", Mode: 0644, Data: []byte("trained instructions")})
				_, err := service.SaveFiles(t.Context(), author, skillworkspace.SaveFilesRequest{WorkspaceID: "team", CapabilityID: original.ID, Scope: original.Scope, Name: original.Name, DisplayName: "Changed", Owner: original.Owner, Files: files, ExpectedRevision: original.Revision})
				if !errors.Is(err, failure) {
					t.Fatalf("save files failure = %v", err)
				}
			} else {
				_, err := service.Save(t.Context(), author, skillworkspace.SaveRequest{WorkspaceID: "team", CapabilityID: original.ID, Scope: registry.ScopePublic, DisplayName: "Changed", ExpectedRevision: original.Revision})
				if !errors.Is(err, failure) {
					t.Fatalf("save failure = %v", err)
				}
			}
			persisted, err := service.Get(t.Context(), author, skillworkspace.GetRequest{WorkspaceID: "team", CapabilityID: original.ID})
			if err != nil || persisted.Revision <= original.Revision || persisted.DisplayName != "Changed" || persisted.Validation == nil || !persisted.Validation.Valid {
				t.Fatalf("editable recovery state = %#v, %v", persisted, err)
			}
			if completeTree && len(persisted.Files) != len(original.Files)+1 {
				t.Fatal("saved tree lost after registry failure")
			}
			if lock := resolveSavedSkill(t, capabilities, author, "team"); lock.SHA256 != before.SHA256 || lock.Scope != before.Scope {
				t.Fatal("failed registry write replaced current runtime")
			}
			fault.saveErr = nil
			if _, err = service.Save(t.Context(), author, skillworkspace.SaveRequest{WorkspaceID: "team", CapabilityID: original.ID, Scope: persisted.Scope, ExpectedRevision: original.Revision}); !errors.Is(err, skillworkspace.ErrRevisionConflict) {
				t.Fatalf("stale recovery = %v", err)
			}
			recovered, err := service.Save(t.Context(), author, skillworkspace.SaveRequest{WorkspaceID: "team", CapabilityID: original.ID, Scope: persisted.Scope, ExpectedRevision: persisted.Revision})
			if err != nil || recovered.RuntimeRevision <= persisted.RuntimeRevision || !reflect.DeepEqual(recovered.Files, persisted.Files) {
				t.Fatalf("recovered = %#v, %v", recovered, err)
			}
			lock := resolveSavedSkill(t, capabilities, author, "team")
			if lock.SHA256 != recovered.Validation.SHA256 || lock.Scope != recovered.Scope {
				t.Fatal("recovery did not activate persisted tree")
			}
		})
	}
}

func TestSkillDeleteFailureKeepsTreeAndRuntimeForCASProtectedRetry(t *testing.T) {
	for _, stage := range []string{"lookup", "delete"} {
		t.Run(stage, func(t *testing.T) {
			service, capabilities, _, author := savedSkillService(t)
			value := createSavedSkill(t, service, author)
			before := resolveSavedSkill(t, capabilities, author, "team")
			failure := errors.New("registry unavailable")
			fault := &unavailableSkillRegistry{Service: capabilities, current: capabilities}
			if stage == "lookup" {
				fault.getErr = failure
			} else {
				fault.deleteErr = failure
			}
			skillworkspace.SetServiceRegistry(service, fault)
			request := skillworkspace.DeleteRequest{WorkspaceID: "team", CapabilityID: value.ID, ExpectedRevision: value.Revision}
			if err := service.Delete(t.Context(), author, request); !errors.Is(err, failure) {
				t.Fatalf("delete failure = %v", err)
			}
			retained, err := service.Get(t.Context(), author, skillworkspace.GetRequest{WorkspaceID: "team", CapabilityID: value.ID})
			if err != nil || !reflect.DeepEqual(retained, value) {
				t.Fatalf("delete lost draft = %#v, %v", retained, err)
			}
			if lock := resolveSavedSkill(t, capabilities, author, "team"); lock != before {
				t.Fatal("failed delete changed runtime lock")
			}
			fault.getErr, fault.deleteErr = nil, nil
			changed, err := service.Save(t.Context(), author, skillworkspace.SaveRequest{WorkspaceID: "team", CapabilityID: value.ID, Scope: value.Scope, ExpectedRevision: value.Revision})
			if err != nil {
				t.Fatal(err)
			}
			if err = service.Delete(t.Context(), author, request); !errors.Is(err, skillworkspace.ErrRevisionConflict) {
				t.Fatalf("stale delete = %v", err)
			}
			request.ExpectedRevision = changed.Revision
			if err = service.Delete(t.Context(), author, request); err != nil {
				t.Fatal(err)
			}
			if _, err = service.Get(t.Context(), author, skillworkspace.GetRequest{WorkspaceID: "team", CapabilityID: value.ID}); !errors.Is(err, skillworkspace.ErrNotFound) {
				t.Fatalf("deleted draft = %v", err)
			}
			if _, err = capabilities.GetReleaseBundle(t.Context(), author, registry.ReleaseBundleRequest{WorkspaceID: "team", CapabilityID: value.ID, Version: before.Version}); err != nil {
				t.Fatalf("history after retried deletion = %v", err)
			}
		})
	}
}

func TestDeleteWithRejectsMissingAndStaleDraftBeforeExternalDelete(t *testing.T) {
	service, _, repository, author := savedSkillService(t)
	value := createSavedSkill(t, service, author)
	calls := 0
	remove := func(skillworkspace.Draft) error { calls++; return nil }
	if err := repository.DeleteWith(t.Context(), "missing", 0, remove); !errors.Is(err, skillworkspace.ErrNotFound) {
		t.Fatalf("missing = %v", err)
	}
	if err := repository.DeleteWith(t.Context(), value.ID, value.Revision+1, remove); !errors.Is(err, skillworkspace.ErrRevisionConflict) {
		t.Fatalf("stale = %v", err)
	}
	if calls != 0 {
		t.Fatal("external delete ran without matching authoring CAS")
	}
	if _, err := repository.Load(t.Context(), value.ID); err != nil {
		t.Fatal(err)
	}
}

func TestSaveFilesRejectsInvalidIdentityAndNeverMutatesExistingTree(t *testing.T) {
	service, capabilities, _, author := savedSkillService(t)
	value := createSavedSkill(t, service, author)
	before := resolveSavedSkill(t, capabilities, author, "team")
	base := skillworkspace.SaveFilesRequest{WorkspaceID: "team", CapabilityID: value.ID, Scope: value.Scope, Name: value.Name, DisplayName: value.DisplayName, Owner: value.Owner, Files: value.Files, ExpectedRevision: value.Revision}
	for _, test := range []struct {
		name string
		edit func(*skillworkspace.SaveFilesRequest)
		want error
	}{
		{"personal scope", func(r *skillworkspace.SaveFilesRequest) { r.Scope = "self" }, skillworkspace.ErrInvalid},
		{"missing origin", func(r *skillworkspace.SaveFilesRequest) { r.WorkspaceID = "" }, skillworkspace.ErrInvalid},
		{"invalid name", func(r *skillworkspace.SaveFilesRequest) { r.Name = "invalid/name" }, skillworkspace.ErrInvalid},
		{"another identity", func(r *skillworkspace.SaveFilesRequest) { r.Name = "other" }, skillworkspace.ErrInvalid},
		{"another origin", func(r *skillworkspace.SaveFilesRequest) { r.WorkspaceID = "other" }, skillworkspace.ErrForbidden},
		{"missing target with revision", func(r *skillworkspace.SaveFilesRequest) { r.CapabilityID = "missing" }, skillworkspace.ErrRevisionConflict},
		{"mismatched metadata", func(r *skillworkspace.SaveFilesRequest) {
			r.Files = []skillworkspace.File{{Path: "SKILL.md", Mode: 0644, Data: []byte("---\nname: other\ndescription: Other\n---\nBody")}}
		}, skillworkspace.ErrInvalid},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := base
			test.edit(&request)
			principal := author
			principal.WorkspaceIDs = []string{"team", "other"}
			principal.Memberships = []identity.Membership{{WorkspaceID: "team", Role: identity.WorkspaceMember}, {WorkspaceID: "other", Role: identity.WorkspaceMember}}
			if _, err := service.SaveFiles(t.Context(), principal, request); !errors.Is(err, test.want) {
				t.Fatalf("save files = %v, want %v", err, test.want)
			}
			retained, err := service.Get(t.Context(), author, skillworkspace.GetRequest{WorkspaceID: "team", CapabilityID: value.ID})
			if err != nil || !reflect.DeepEqual(retained, value) {
				t.Fatalf("rejected request changed tree = %#v, %v", retained, err)
			}
			if lock := resolveSavedSkill(t, capabilities, author, "team"); lock != before {
				t.Fatal("rejected request changed runtime")
			}
		})
	}
	viewer := identity.Principal{SubjectID: "viewer", Memberships: []identity.Membership{{WorkspaceID: "team", Role: identity.WorkspaceViewer}}}
	if _, err := service.SaveFiles(t.Context(), viewer, base); !errors.Is(err, skillworkspace.ErrForbidden) {
		t.Fatalf("viewer = %v", err)
	}
	skillworkspace.SetServiceRegistry(service, nil)
	if _, err := service.SaveFiles(t.Context(), author, base); !errors.Is(err, skillworkspace.ErrInvalid) {
		t.Fatalf("no registry = %v", err)
	}
	if _, err := service.Save(t.Context(), author, skillworkspace.SaveRequest{WorkspaceID: "team", CapabilityID: value.ID, Scope: value.Scope, ExpectedRevision: value.Revision}); !errors.Is(err, skillworkspace.ErrInvalid) {
		t.Fatalf("final save without registry = %v", err)
	}
}

func TestFinalSkillSaveRejectsUnsupportedScopeAndRenamedSkill(t *testing.T) {
	service, capabilities, _, author := savedSkillService(t)
	value := createSavedSkill(t, service, author)
	if _, err := service.Save(t.Context(), author, skillworkspace.SaveRequest{WorkspaceID: "team", CapabilityID: value.ID, Scope: "self", ExpectedRevision: value.Revision}); !errors.Is(err, skillworkspace.ErrInvalid) {
		t.Fatalf("personal final save = %v", err)
	}
	before := resolveSavedSkill(t, capabilities, author, "team")
	invalid, err := service.SaveFile(t.Context(), author, skillworkspace.SaveFileRequest{WorkspaceID: "team", CapabilityID: value.ID, Path: "SKILL.md", DataBase64: base64.StdEncoding.EncodeToString([]byte("---\nname: other\ndescription: Other\n---\nBody")), ExpectedRevision: value.Revision})
	if err != nil || invalid.Validation == nil || invalid.Validation.Valid {
		t.Fatalf("renamed intermediate tree = %#v, %v", invalid, err)
	}
	if _, err = service.Save(t.Context(), author, skillworkspace.SaveRequest{WorkspaceID: "team", CapabilityID: value.ID, Scope: value.Scope, ExpectedRevision: invalid.Revision}); !errors.Is(err, skillworkspace.ErrInvalid) {
		t.Fatalf("renamed final save = %v", err)
	}
	if lock := resolveSavedSkill(t, capabilities, author, "team"); lock != before {
		t.Fatal("renamed tree replaced stable skill")
	}
}
