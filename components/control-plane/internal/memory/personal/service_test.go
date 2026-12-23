package personalmemory_test

import (
	"context"
	"errors"
	"testing"
	"time"

	memory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	memorytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/personalmemory"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func testPrincipal(id string) identity.Principal {
	return identity.Principal{SubjectID: id, Status: identity.UserActive}
}

func TestMemoryEnabledStatePreservesExplicitExpiryAndUserIsolation(t *testing.T) {
	service, err := memory.New(memorytest.New())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	candidate, err := service.SaveMemory(ctx, testPrincipal("user-a"), memory.SaveMemoryRequest{Category: memory.CategoryExpertise, Title: "Go tests", Content: "Run race checks for concurrent repositories.", ExpirationDate: new("2099-01-02")})
	if err != nil {
		t.Fatal(err)
	}
	if !candidate.Enabled || candidate.Revision != 1 {
		t.Fatalf("memory = %#v", candidate)
	}
	confirmed, err := service.SetMemoryState(ctx, testPrincipal("user-a"), memory.SetMemoryStateRequest{ID: candidate.ID, Enabled: true, ExpectedRevision: candidate.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if !confirmed.Enabled || confirmed.Revision != 2 {
		t.Fatalf("confirmed = %#v", confirmed)
	}
	if confirmed.ExpirationDate != "2099-01-02" {
		t.Fatalf("confirmed memory must not inherit candidate expiry: %#v", confirmed.ExpirationDate)
	}
	if _, err = service.GetMemory(ctx, testPrincipal("user-b"), candidate.ID); !errors.Is(err, memory.ErrNotFound) {
		t.Fatalf("cross-user read: %v", err)
	}
	disabled, err := service.SetMemoryState(ctx, testPrincipal("user-a"), memory.SetMemoryStateRequest{ID: confirmed.ID, ExpectedRevision: confirmed.Revision, Enabled: false})
	if err != nil || disabled.Enabled || disabled.ExpirationDate != "2099-01-02" {
		t.Fatalf("toggle reset expiry: %+v %v", disabled, err)
	}

}

func TestExplicitUserMemoryIsConfirmedAndSensitiveMaterialRejected(t *testing.T) {
	service, _ := memory.New(memorytest.New())
	value, err := service.SaveMemory(context.Background(), testPrincipal("user-a"), memory.SaveMemoryRequest{Category: memory.CategoryPreference, Title: "Language", Content: "Use Chinese for product discussions."})
	if err != nil {
		t.Fatal(err)
	}
	if !value.Enabled || value.ExpirationDate != "" {
		t.Fatalf("memory = %#v", value)
	}
	_, err = service.SaveMemory(context.Background(), testPrincipal("user-a"), memory.SaveMemoryRequest{Category: memory.CategoryPreference, Title: "credential", Content: "api_key=super-secret-value"})
	if !errors.Is(err, memory.ErrSensitive) {
		t.Fatalf("error = %v, want ErrSensitive", err)
	}
}

func TestMemoryHistoryRestoreUsesPrincipalAndCurrentRevisionCAS(t *testing.T) {
	engine, _ := memory.New(memorytest.New())
	owner := testPrincipal("user-a")
	value, err := engine.SaveMemory(t.Context(), owner, memory.SaveMemoryRequest{Category: memory.CategoryExpertise, Title: "history", Content: "first"})
	if err != nil {
		t.Fatal(err)
	}
	value, err = engine.SaveMemory(t.Context(), owner, memory.SaveMemoryRequest{ID: value.ID, Category: value.Category, Title: value.Title, Content: "second", ExpectedRevision: value.Revision})
	if err != nil {
		t.Fatal(err)
	}
	history, err := engine.History(t.Context(), owner, value.ID)
	if err != nil || len(history) != 2 || history[0].Content != "first" {
		t.Fatalf("history=%#v err=%v", history, err)
	}
	if _, err = engine.History(t.Context(), testPrincipal("user-b"), value.ID); !errors.Is(err, memory.ErrNotFound) {
		t.Fatalf("other user history error=%v", err)
	}
	if _, err = engine.RestoreMemory(t.Context(), owner, memory.RestoreMemoryRequest{ID: value.ID, Revision: 1, ExpectedRevision: 1}); !errors.Is(err, memory.ErrRevisionConflict) {
		t.Fatalf("stale restore=%v", err)
	}
	restored, err := engine.RestoreMemory(t.Context(), owner, memory.RestoreMemoryRequest{ID: value.ID, Revision: 1, ExpectedRevision: 2})
	if err != nil || restored.Revision != 3 || restored.Content != "first" {
		t.Fatalf("restored=%#v err=%v", restored, err)
	}
	if err = engine.DeleteMemory(t.Context(), owner, memory.DeleteMemoryRequest{ID: value.ID, ExpectedRevision: restored.Revision}); err != nil {
		t.Fatal(err)
	}
	if _, err = engine.RestoreMemory(t.Context(), owner, memory.RestoreMemoryRequest{ID: value.ID, Revision: 1, ExpectedRevision: restored.Revision}); !errors.Is(err, memory.ErrNotFound) {
		t.Fatalf("deleted restore=%v", err)
	}
}

func TestSnapshotFreezesProfileAndRelevantConfirmedMemories(t *testing.T) {
	repository := memorytest.New()
	service, _ := memory.New(repository)
	ctx := context.Background()
	principal := testPrincipal("user-a")
	profile, err := service.SaveProfile(ctx, principal, memory.SaveProfileRequest{Name: "Architecture partner", Role: "Challenge module boundaries", BehaviorInstructions: "Lead with evidence.", LongTermGoals: []string{"Keep modules deep"}, MakeDefault: true})
	if err != nil {
		t.Fatal(err)
	}
	preference, _ := service.SaveMemory(ctx, principal, memory.SaveMemoryRequest{Category: memory.CategoryPreference, Title: "Language", Content: "Use Chinese."})
	expertise, _ := service.SaveMemory(ctx, principal, memory.SaveMemoryRequest{Category: memory.CategoryExpertise, Title: "Go concurrency", Content: "Run race tests for Go repository changes."})
	_, _ = service.SaveMemory(ctx, principal, memory.SaveMemoryRequest{Category: memory.CategoryExpertise, Title: "CSS", Content: "Use min-width zero for truncation."})
	snapshot, err := service.CreateSnapshot(ctx, principal, memory.CreateSnapshotRequest{Query: "Go repository concurrency"})
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Profile == nil || snapshot.Profile.ProfileID != profile.ID || len(snapshot.Entries) != 3 {
		t.Fatalf("snapshot = %#v", snapshot)
	}
	if snapshot.Entries[0].MemoryID != preference.ID && snapshot.Entries[1].MemoryID != preference.ID && snapshot.Entries[2].MemoryID != preference.ID {
		t.Fatalf("preference missing: %#v", snapshot.Entries)
	}
	if snapshot.Entries[0].MemoryID != expertise.ID && snapshot.Entries[1].MemoryID != expertise.ID && snapshot.Entries[2].MemoryID != expertise.ID {
		t.Fatalf("expertise missing: %#v", snapshot.Entries)
	}
	_, err = service.SetMemoryState(ctx, principal, memory.SetMemoryStateRequest{ID: expertise.ID, Enabled: false, ExpectedRevision: expertise.Revision})
	if err != nil {
		t.Fatal(err)
	}
	frozen, err := service.GetSnapshot(ctx, principal, snapshot.ID)
	if err != nil || frozen.SHA256 != snapshot.SHA256 || frozen.Entries[1].Revision != snapshot.Entries[1].Revision {
		t.Fatalf("frozen = %#v, err = %v", frozen, err)
	}
}

func TestPausedMemoryCreatesEmptyAuditableSnapshot(t *testing.T) {
	service, _ := memory.New(memorytest.New())
	principal := testPrincipal("user-a")
	settings, err := service.SaveSettings(context.Background(), principal, memory.SaveSettingsRequest{Paused: true})
	if err != nil || !settings.Paused {
		t.Fatalf("settings = %#v, err = %v", settings, err)
	}
	snapshot, err := service.CreateSnapshot(context.Background(), principal, memory.CreateSnapshotRequest{Query: "anything"})
	if err != nil {
		t.Fatal(err)
	}
	if !snapshot.Paused || len(snapshot.Entries) != 0 || snapshot.Summary != "" {
		t.Fatalf("snapshot = %#v", snapshot)
	}
}

func TestExpiredMemoryDoesNotEnterSnapshot(t *testing.T) {
	repository := memorytest.New()
	serviceValue, _ := memory.New(repository)
	service := serviceValue
	expires := time.Now().UTC().AddDate(0, 0, -1).Format("2006-01-02")
	_, err := service.SaveMemory(context.Background(), testPrincipal("user-a"), memory.SaveMemoryRequest{Category: memory.CategoryIdentityGoal, Title: "Old goal", Content: "Ship the obsolete milestone.", ExpirationDate: &expires})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := service.CreateSnapshot(context.Background(), testPrincipal("user-a"), memory.CreateSnapshotRequest{})
	if err != nil || len(snapshot.Entries) != 0 {
		t.Fatalf("snapshot = %#v, err = %v", snapshot, err)
	}
}
