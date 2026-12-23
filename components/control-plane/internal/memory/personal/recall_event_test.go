package personalmemory_test

import (
	"errors"
	"testing"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	memory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	memorytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/personalmemory"
)

func TestRecallEventReadsOnlyExactOwnerRecord(t *testing.T) {
	repo := memorytest.New()
	value := memory.RecallEvent{ID: "record", UserID: "owner", Selected: []memory.RecallItem{{ID: "memory", Revision: 1, Content: "historical"}}}
	if err := repo.SaveRecallEvent(t.Context(), value); err != nil {
		t.Fatal(err)
	}
	service, _ := memory.New(repo)
	got, err := service.GetRecallEvent(t.Context(), testPrincipal("owner"), "record")
	if err != nil || got.Selected[0].Content != "historical" {
		t.Fatalf("exact record %+v %v", got, err)
	}
	for _, id := range []string{"missing", " record "} {
		if _, err = service.GetRecallEvent(t.Context(), testPrincipal("owner"), id); !errors.Is(err, memory.ErrNotFound) {
			t.Fatalf("nonexact %q %v", id, err)
		}
	}
	if _, err = service.GetRecallEvent(t.Context(), testPrincipal("other"), "record"); !errors.Is(err, memory.ErrNotFound) {
		t.Fatal(err)
	}
	if _, err = service.GetRecallEvent(t.Context(), identity.Principal{}, "record"); err == nil {
		t.Fatal("anonymous read accepted")
	}
	if _, err = service.GetRecallEvent(t.Context(), testPrincipal("owner"), " "); !errors.Is(err, memory.ErrInvalid) {
		t.Fatal(err)
	}
}
