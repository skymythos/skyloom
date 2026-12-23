package state

import (
	"errors"
	observation "github.com/SkyMythos-ai/fusion-harness/contracts/observability/v1"
	"testing"
	"time"
)

func TestObservationFactsAreFencedAndReplaySafe(t *testing.T) {
	store, fence := journalFixture(t)
	attempt, err := store.BeginAttempt(t.Context(), fence, "node", "model", nil)
	if err != nil {
		t.Fatal(err)
	}
	f := observation.Fact{ID: "call", Kind: "usage", At: time.Now().UTC(), InputTokens: 12, UsageKnown: true}
	for range 2 {
		if err = store.RecordObservation(t.Context(), fence, attempt, f); err != nil {
			t.Fatal(err)
		}
	}
	saved, _ := store.GetRun(t.Context(), "run")
	if len(saved.Observations) != 1 || saved.Observations[0].AttemptID != attempt.ID || saved.Observations[0].WorkspaceID != saved.WorkspaceID {
		t.Fatalf("invalid source commit: %+v", saved.Observations)
	}
	if _, err = store.AcquireWriter(t.Context(), "run", 1, 1); err != nil {
		t.Fatal(err)
	}
	if err = store.RecordObservation(t.Context(), fence, attempt, f); !errors.Is(err, ErrStaleWriter) {
		t.Fatalf("stale writer accepted: %v", err)
	}
}

func TestLegacyBaselineSurvivesJournalUpgradeOnce(t *testing.T) {
	store, fence := journalFixture(t)
	before, _ := store.GetRun(t.Context(), "run")
	baseline := observation.Fact{ID: "baseline", Kind: "baseline_usage", WorkspaceID: before.WorkspaceID, ExecutionID: "run", At: time.Now().UTC(), InputTokens: 12}
	first, err := store.ImportObservationBaseline(t.Context(), fence, []observation.Fact{baseline})
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.ImportObservationBaseline(t.Context(), fence, []observation.Fact{baseline})
	if err != nil || second.Sequence != first.Sequence || len(second.Observations) != 1 {
		t.Fatalf("baseline duplicated: %+v %v", second, err)
	}
	baseline.WorkspaceID = "foreign"
	if _, err = store.ImportObservationBaseline(t.Context(), fence, []observation.Fact{baseline}); !errors.Is(err, ErrRunConflict) {
		t.Fatal(err)
	}
	baseline.WorkspaceID = before.WorkspaceID
	baseline.InputTokens = -1
	if _, err = store.ImportObservationBaseline(t.Context(), fence, []observation.Fact{baseline}); err == nil {
		t.Fatal("negative baseline accepted")
	}
}
