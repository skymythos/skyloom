package taskqueue

import (
	"context"
	"testing"
	"time"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
)

func TestMergeRequestSourcesRespectWorkspaceAndProjectAndCacheIsolation(t *testing.T) {
	f := newQueueFixture(t)
	if err := f.store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	snapshot := taskSnapshot("published", "completed", 1)
	snapshot["repository"] = "https://git.test/a/b.git"
	snapshot["git"] = map[string]any{"connectorId": "git"}
	snapshot["mergeRequest"] = map[string]any{"provider": "github", "url": "https://git.test/a/b/pull/1", "number": 1}
	f.task(t, "published", "publication", time.Now().Add(-400*24*time.Hour), map[string]any{"creation": map[string]any{"status": "succeeded"}, "request": map[string]any{"title": "publication", "projectId": "p", "createdByUserId": "publisher", "repository": "https://git.test/a/b.git"}, "finalSnapshot": snapshot})
	sources, err := f.store.MergeRequestSources(t.Context(), "ws", "p")
	if err != nil || len(sources) != 1 || sources[0].CreatedByUserID != "publisher" || sources[0].Number != 1 {
		t.Fatalf("historical publication missing %+v %v", sources, err)
	}
	for _, scope := range [][2]string{{"other", "p"}, {"ws", "other"}} {
		sources, err = f.store.MergeRequestSources(t.Context(), scope[0], scope[1])
		if err != nil || len(sources) != 0 {
			t.Fatalf("scope leaked %+v %v", sources, err)
		}
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	value := MergeRequestCache{Item: MergeRequestItem{ID: "id", State: "open", ObservedAt: &now}, NextAttemptAt: now.Add(time.Minute), ProviderUpdatedAt: now}
	if err = f.store.SaveMergeRequestCache(t.Context(), "ws", "id", value); err != nil {
		t.Fatal(err)
	}
	if _, found, err := f.store.ReadMergeRequestCache(t.Context(), "other", "id"); err != nil || found {
		t.Fatal("cache crossed workspace", err)
	}

	calls := 0
	reader := func(context.Context, MergeRequestSource) (gitconnector.MergeRequestState, error) {
		calls++
		merged := now.Add(-time.Minute)
		return gitconnector.MergeRequestState{State: "merged", CreatedAt: now.Add(-400 * 24 * time.Hour), UpdatedAt: now, MergedAt: &merged, URL: "https://git.test/a/b/pull/1", Title: "publication"}, nil
	}
	query := MergeRequestQuery{WorkspaceID: "ws", ProjectID: "p", From: now.Add(-time.Hour), To: now, Page: 1, Size: 20}
	service := MergeRequestReporter{Authorize: func(context.Context, MergeRequestSource) error { return nil }, Repository: f.store, Read: reader, Now: func() time.Time { return now }}
	report, err := service.Report(t.Context(), query)
	if err != nil || report.MergedInPeriod == nil || *report.MergedInPeriod != 1 || calls != 1 {
		t.Fatalf("persistent reconciliation failed %+v %v", report, err)
	}
	report, err = service.Report(t.Context(), query)
	if err != nil || report.Known != 1 || calls != 1 {
		t.Fatalf("persistent cache not reused %+v %v calls=%d", report, err, calls)
	}
	older := value
	older.Item.State = "closed"
	older.ProviderUpdatedAt = now.Add(-time.Hour)
	if err = f.store.SaveMergeRequestCache(t.Context(), "ws", "id", older); err != nil {
		t.Fatal(err)
	}
	got, found, err := f.store.ReadMergeRequestCache(t.Context(), "ws", "id")
	if err != nil || !found || got.Item.State != "open" {
		t.Fatalf("stale provider update won %+v %v", got, err)
	}
}
