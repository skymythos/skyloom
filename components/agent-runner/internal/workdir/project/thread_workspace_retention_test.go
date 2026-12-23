package project

import (
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestEligibleForAutoGCMatchesLeanPolicy(t *testing.T) {
	t.Parallel()
	for _, keep := range []int{0, 1, 3, 5} {
		for _, rank := range []int{0, 1, 3, 5, 10} {
			if EligibleForAutoGC(keep, rank, true) {
				t.Fatalf("dirty worktree must never be eligible (keep=%d rank=%d)", keep, rank)
			}
		}
	}
	if EligibleForAutoGC(3, 2, false) {
		t.Fatal("within retention window should not be eligible")
	}
	if !EligibleForAutoGC(3, 3, false) || !EligibleForAutoGC(3, 8, false) {
		t.Fatal("clean excess worktree should be eligible")
	}
}

func TestCleanupReadOnlyExcessSkipsMissingOrUnverifiableManifest(t *testing.T) {
	t.Parallel()
	w := NewThreadWorkspace(t.TempDir())
	threads := []api.Thread{
		{ID: "t-newest", WorkspaceID: "ws-1", ProjectID: "p-1"},
		{ID: "t-older-unknown", WorkspaceID: "ws-1", ProjectID: "p-1"},
	}
	cleaned, skipped, err := w.CleanupReadOnlyExcess(t.Context(), threads, 1)
	if err != nil || len(cleaned) != 0 || len(skipped) != 1 || skipped[0] != "t-older-unknown" {
		t.Fatalf("unverifiable manifest must fail closed: cleaned=%v skipped=%v err=%v", cleaned, skipped, err)
	}
}
