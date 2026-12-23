package workspaceagent_test

import (
	"context"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
)

type fakePersonalMemoryService struct {
	principal identity.Principal
	request   personalmemory.CreateSnapshotRequest
	snapshot  personalmemory.Snapshot
}

func (f *fakePersonalMemoryService) CreateSnapshot(_ context.Context, principal identity.Principal, request personalmemory.CreateSnapshotRequest) (personalmemory.Snapshot, error) {
	f.principal, f.request = principal, request
	return f.snapshot, nil
}

func TestContextAssemblerFreezesExistingPersonalMemoryAuthority(t *testing.T) {
	memory := &fakePersonalMemoryService{snapshot: personalmemory.Snapshot{
		ID: "personal-snapshot-1", SHA256: snapshotSHA256, Summary: "preference: Language — Chinese",
	}}
	assembler, err := workspaceagent.NewContextAssembler(memory)
	if err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	got, err := assembler.Assemble(t.Context(), workspaceagent.AssembleContextRequest{Principal: principal, Query: "  分析仓库  ", ProfileID: " profile-a "})
	if err != nil {
		t.Fatal(err)
	}
	if memory.principal.SubjectID != principal.SubjectID || memory.request.Query != "分析仓库" || memory.request.ProfileID != "profile-a" {
		t.Fatalf("snapshot request = principal %#v request %#v", memory.principal, memory.request)
	}
	if got.SnapshotID != memory.snapshot.ID || got.SHA256 != memory.snapshot.SHA256 || got.Summary != memory.snapshot.Summary {
		t.Fatalf("PersonalContext = %#v", got)
	}
}

func TestContextAssemblerKeepsPausedSnapshotAuditableAndEmpty(t *testing.T) {
	memory := &fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "personal-snapshot-paused", SHA256: snapshotSHA256, Paused: true}}
	assembler, _ := workspaceagent.NewContextAssembler(memory)
	got, err := assembler.Assemble(t.Context(), workspaceagent.AssembleContextRequest{Principal: identity.Principal{SubjectID: "user-a"}, Query: "query"})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Paused || got.SnapshotID == "" || got.SHA256 == "" || got.Summary != "" {
		t.Fatalf("paused PersonalContext = %#v", got)
	}
}
