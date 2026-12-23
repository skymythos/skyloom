package personalmemory_test

import (
	"testing"
	"time"

	memory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	memorytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/personalmemory"
)

func TestMemoryRepositoryRecallPaginationHasStableExactTotal(t *testing.T) {
	repository := memorytest.New()
	base := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	for index, id := range []string{"recall-a", "recall-b", "recall-c"} {
		if err := repository.SaveRecallEvent(t.Context(), memory.RecallEvent{ID: id, UserID: "user-a", CreatedAt: base.Add(time.Duration(index) * time.Second)}); err != nil {
			t.Fatal(err)
		}
	}
	page, total, err := repository.ListRecallEventsPage(t.Context(), "user-a", 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if total != 3 || len(page) != 1 || page[0].ID != "recall-b" {
		t.Fatalf("page=%#v total=%d", page, total)
	}
}
