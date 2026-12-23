package skillworkspace_test

import (
	"encoding/base64"
	"errors"
	"testing"

	registry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	skillworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/workspace"
)

func TestSaveFilesCreatesEditableCurrentSkillAndRejectsConcurrentReplacement(t *testing.T) {
	service, capabilities, _, author := savedSkillService(t)
	request := skillworkspace.SaveFilesRequest{WorkspaceID: "team", Scope: registry.ScopeWorkspace, Name: "review", DisplayName: "Review", Owner: "Author", Files: []skillworkspace.File{{Path: "SKILL.md", Mode: 0644, Data: []byte("---\nname: review\ndescription: Review changes\n---\n# Review\n")}, {Path: "scripts/check.sh", Mode: 0755, Data: []byte("#!/bin/sh\nexit 0\n")}}}
	created, err := service.SaveFiles(t.Context(), author, request)
	if err != nil || created.Validation == nil || !created.Validation.Valid || created.OwnerUserID != author.SubjectID {
		t.Fatalf("save files = %#v, %v", created, err)
	}
	resolveSavedSkill(t, capabilities, author, "team")
	editable, err := service.Get(t.Context(), author, skillworkspace.GetRequest{WorkspaceID: "team", CapabilityID: created.ID})
	if err != nil || len(editable.Files) != 2 {
		t.Fatalf("editable = %#v, %v", editable, err)
	}
	listed, err := service.List(t.Context(), author, skillworkspace.ListRequest{WorkspaceID: "team"})
	if err != nil || len(listed) != 1 || listed[0].ID != created.ID {
		t.Fatalf("catalog = %#v, %v", listed, err)
	}
	if _, err = service.SaveFiles(t.Context(), author, request); !errors.Is(err, skillworkspace.ErrRevisionConflict) {
		t.Fatalf("duplicate creation = %v", err)
	}
	manual, err := service.SaveFile(t.Context(), author, skillworkspace.SaveFileRequest{WorkspaceID: "team", CapabilityID: created.ID, Path: "notes.md", DataBase64: base64.StdEncoding.EncodeToString([]byte("Human edits")), ExpectedRevision: created.Revision})
	if err != nil {
		t.Fatal(err)
	}
	request.CapabilityID, request.ExpectedRevision = created.ID, created.Revision
	if _, err = service.SaveFiles(t.Context(), author, request); !errors.Is(err, skillworkspace.ErrRevisionConflict) {
		t.Fatalf("replacement over concurrent human edit = %v", err)
	}
	retained, err := service.Get(t.Context(), author, skillworkspace.GetRequest{WorkspaceID: "team", CapabilityID: created.ID})
	if err != nil || retained.Revision != manual.Revision || len(retained.Files) != 3 {
		t.Fatalf("human edit lost = %#v, %v", retained, err)
	}
	request.ExpectedRevision = manual.Revision
	replaced, err := service.SaveFiles(t.Context(), author, request)
	if err != nil || replaced.ID != created.ID || replaced.Revision <= manual.Revision || len(replaced.Files) != 2 {
		t.Fatalf("explicit replacement = %#v, %v", replaced, err)
	}
}

func TestSaveFilesRejectsInvalidCompleteTreeWithoutChangingSavedState(t *testing.T) {
	service, capabilities, _, author := savedSkillService(t)
	value := createSavedSkill(t, service, author)
	before := resolveSavedSkill(t, capabilities, author, "team")
	_, err := service.SaveFiles(t.Context(), author, skillworkspace.SaveFilesRequest{WorkspaceID: "team", CapabilityID: value.ID, Scope: registry.ScopeWorkspace, Name: value.Name, DisplayName: value.DisplayName, Owner: value.Owner, ExpectedRevision: value.Revision, Files: []skillworkspace.File{{Path: "SKILL.md", Mode: 0644, Data: []byte("incomplete")}}})
	if !errors.Is(err, skillworkspace.ErrInvalid) {
		t.Fatalf("invalid tree = %v", err)
	}
	after, err := service.Get(t.Context(), author, skillworkspace.GetRequest{WorkspaceID: "team", CapabilityID: value.ID})
	if err != nil || after.Revision != value.Revision {
		t.Fatalf("invalid tree changed authoring state = %#v, %v", after, err)
	}
	if current := resolveSavedSkill(t, capabilities, author, "team"); current.SHA256 != before.SHA256 {
		t.Fatal("invalid tree changed runtime snapshot")
	}
}
