package taskqueue

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
)

type mrFixture struct {
	mu      sync.Mutex
	sources []MergeRequestSource
	cache   map[string]MergeRequestCache
	err     error
}

func (f *mrFixture) MergeRequestSources(context.Context, string, string) ([]MergeRequestSource, error) {
	return f.sources, nil
}
func (f *mrFixture) ReadMergeRequestCache(_ context.Context, _, key string) (MergeRequestCache, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.cache[key]
	return v, ok, f.err
}
func (f *mrFixture) SaveMergeRequestCache(_ context.Context, _, key string, v MergeRequestCache) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cache[key] = v
	return f.err
}
func TestMergeRequestReportDeduplicatesAndPreservesStale(t *testing.T) {
	now := time.Date(2026, 10, 29, 0, 0, 0, 0, time.UTC)
	q := MergeRequestQuery{WorkspaceID: "w", From: now.Add(-24 * time.Hour), To: now, Page: 1, Size: 20}
	source := MergeRequestSource{TaskID: "a", Repository: "https://git.test/team/repo.git", Provider: "github", Number: 1}
	second := source
	second.TaskID = "b"
	second.Repository = "https://git.test/team/repo"
	f := &mrFixture{sources: []MergeRequestSource{source, second}, cache: map[string]MergeRequestCache{}}
	calls := 0
	reader := func(context.Context, MergeRequestSource) (gitconnector.MergeRequestState, error) {
		calls++
		merged := q.From
		return gitconnector.MergeRequestState{State: "merged", CreatedAt: q.To, MergedAt: &merged, Title: "PR"}, nil
	}
	service := MergeRequestReporter{Authorize: func(context.Context, MergeRequestSource) error { return nil }, Repository: f, Read: reader, Now: func() time.Time { return now }}
	report, err := service.Report(t.Context(), q)
	if err != nil || report.Total != 1 || calls != 1 || *report.MergedInPeriod != 1 || *report.CreatedInPeriod != 0 || len(report.Items[0].SourceTaskIDs) != 2 {
		t.Fatalf("unexpected report %+v err=%v calls=%d", report, err, calls)
	}
	_, err = service.Report(t.Context(), q)
	if err != nil || calls != 1 {
		t.Fatal("fresh cache must suppress provider request")
	}
	now = now.Add(6 * time.Minute)
	service.Read = func(context.Context, MergeRequestSource) (gitconnector.MergeRequestState, error) {
		return gitconnector.MergeRequestState{}, gitconnector.ErrRemoteUnauthorized
	}
	report, err = service.Report(t.Context(), q)
	if err != nil || report.Stale != 1 || report.MergedInPeriod != nil || report.Items[0].State != "merged" {
		t.Fatalf("stale snapshot lost %+v %v", report, err)
	}
	report, err = service.Report(t.Context(), q)
	if err != nil || report.Stale != 1 {
		t.Fatalf("stale cache became fresh %+v %v", report, err)
	}
}
func TestMergeRequestReportBudgetAndCacheFailure(t *testing.T) {
	now := time.Now().UTC()
	q := MergeRequestQuery{WorkspaceID: "w", From: now.Add(-time.Hour), To: now, Page: 1, Size: 100}
	f := &mrFixture{cache: map[string]MergeRequestCache{}}
	for i := 1; i <= 23; i++ {
		f.sources = append(f.sources, MergeRequestSource{Repository: "https://git.test/a/b", Provider: "gitlab", Number: i})
	}
	var mu sync.Mutex
	calls := 0
	service := MergeRequestReporter{Authorize: func(context.Context, MergeRequestSource) error { return nil }, Repository: f, Now: func() time.Time { return now }, Read: func(context.Context, MergeRequestSource) (gitconnector.MergeRequestState, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		return gitconnector.MergeRequestState{}, gitconnector.ErrMergeRequestNotFound
	}}
	r, err := service.Report(t.Context(), q)
	if err != nil || calls != 20 || r.Unknown != 23 || r.MergedInPeriod != nil || r.Counts["closed"] != 0 {
		t.Fatalf("budget/unknown contract %+v calls=%d err=%v", r, calls, err)
	}
	f.err = errors.New("database failed")
	if _, err = service.Report(t.Context(), q); err == nil {
		t.Fatal("cache failure must fail report")
	}
}

func TestMergeRequestCacheRequiresCurrentAuthorization(t *testing.T) {
	now := time.Now().UTC()
	q := MergeRequestQuery{WorkspaceID: "w", From: now.Add(-time.Hour), To: now.Add(time.Hour), Page: 1, Size: 20}
	first := MergeRequestSource{TaskID: "a", Repository: "https://git.test/a/b", Provider: "github", Number: 1}
	second := first
	second.TaskID = "b"
	f := &mrFixture{sources: []MergeRequestSource{first, second}, cache: map[string]MergeRequestCache{}}
	allowed := map[string]bool{"a": true, "b": true}
	selected := ""
	svc := MergeRequestReporter{Repository: f, Now: func() time.Time { return now }, Authorize: func(_ context.Context, s MergeRequestSource) error {
		if allowed[s.TaskID] {
			return nil
		}
		return errors.New("revoked")
	}, Read: func(_ context.Context, s MergeRequestSource) (gitconnector.MergeRequestState, error) {
		selected = s.TaskID
		return gitconnector.MergeRequestState{Title: "private", State: "open", CreatedAt: now, UpdatedAt: now}, nil
	}}
	if _, err := svc.Report(t.Context(), q); err != nil || selected != "a" {
		t.Fatalf("selected=%s err=%v", selected, err)
	}
	allowed["a"] = false
	report, err := svc.Report(t.Context(), q)
	if err != nil || report.Known != 1 || report.Items[0].Title != "private" {
		t.Fatalf("second source: %+v %v", report, err)
	}
	allowed["b"] = false
	report, err = svc.Report(t.Context(), q)
	if err != nil || report.Unknown != 1 || report.Known != 0 || report.Items[0].Title != "" || report.Items[0].CreatedAt != nil || report.Items[0].State != "unknown" || report.CreatedInPeriod != nil {
		t.Fatalf("revoked: %+v %v", report, err)
	}
	delete(f.cache, mergeRequestIdentity(first))
	allowed["b"] = true
	selected = ""
	if _, err = svc.Report(t.Context(), q); err != nil || selected != "b" {
		t.Fatalf("fallback selected=%s err=%v", selected, err)
	}
}

func TestMergeRequestAuthorizesAllGroupsBeforeReads(t *testing.T) {
	now := time.Now().UTC()
	f := &mrFixture{sources: []MergeRequestSource{{TaskID: "a", Repository: "https://git.test/a/b", Provider: "github", Number: 1}, {TaskID: "b", Repository: "https://git.test/a/b", Provider: "github", Number: 2}}, cache: map[string]MergeRequestCache{}}
	credentials := map[string]bool{}
	svc := MergeRequestReporter{Repository: f, Now: func() time.Time { return now }, Authorize: func(_ context.Context, s MergeRequestSource) error { credentials[s.TaskID] = true; return nil }, Read: func(_ context.Context, s MergeRequestSource) (gitconnector.MergeRequestState, error) {
		if len(credentials) != 2 || !credentials[s.TaskID] {
			return gitconnector.MergeRequestState{}, errors.New("read before all authorizations")
		}
		return gitconnector.MergeRequestState{State: "open", CreatedAt: now, UpdatedAt: now}, nil
	}}
	report, err := svc.Report(t.Context(), MergeRequestQuery{WorkspaceID: "w", From: now.Add(-time.Hour), To: now.Add(time.Hour), Page: 1, Size: 20})
	if err != nil || report.Known != 2 {
		t.Fatalf("report=%+v err=%v", report, err)
	}
}

func TestMergeRequestBudgetPrioritizesUnattemptedAndOldest(t *testing.T) {
	now := time.Now().UTC()
	q := MergeRequestQuery{WorkspaceID: "w", From: now.Add(-time.Hour), To: now.Add(time.Hour), Page: 1, Size: 100}
	f := &mrFixture{cache: map[string]MergeRequestCache{}}
	for i := 1; i <= 21; i++ {
		f.sources = append(f.sources, MergeRequestSource{Repository: "https://git.test/a/b", Provider: "gitlab", Number: i})
	}
	var mu sync.Mutex
	calls := map[int]int{}
	svc := MergeRequestReporter{Repository: f, Now: func() time.Time { return now }, Authorize: func(context.Context, MergeRequestSource) error { return nil }, Read: func(_ context.Context, s MergeRequestSource) (gitconnector.MergeRequestState, error) {
		mu.Lock()
		calls[s.Number]++
		mu.Unlock()
		return gitconnector.MergeRequestState{}, gitconnector.ErrRemoteUnavailable
	}}
	if _, err := svc.Report(t.Context(), q); err != nil {
		t.Fatal(err)
	}
	missing := 0
	for i := 1; i <= 21; i++ {
		if calls[i] == 0 {
			missing = i
		}
	}
	if missing == 0 || len(calls) != 20 {
		t.Fatalf("first calls=%v", calls)
	}
	now = now.Add(2 * time.Minute)
	if _, err := svc.Report(t.Context(), q); err != nil {
		t.Fatal(err)
	}
	if calls[missing] != 1 {
		t.Fatalf("unattempted %d starved: %v", missing, calls)
	}
	// A cached identity with an older due time also outranks newer failures.
	for _, source := range f.sources {
		key := mergeRequestIdentity(source)
		entry := f.cache[key]
		entry.NextAttemptAt = now.Add(-time.Minute)
		f.cache[key] = entry
	}
	target := f.sources[20]
	entry := f.cache[mergeRequestIdentity(target)]
	entry.NextAttemptAt = now.Add(-2 * time.Minute)
	f.cache[mergeRequestIdentity(target)] = entry
	before := calls[target.Number]
	if _, err := svc.Report(t.Context(), q); err != nil {
		t.Fatal(err)
	}
	if calls[target.Number] != before+1 {
		t.Fatalf("oldest %d starved: %v", target.Number, calls)
	}
}
