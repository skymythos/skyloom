package taskqueue

import (
	"testing"
	"time"
)

func TestOverviewBuckets(t *testing.T) {
	from := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	to := from.Add(49 * time.Hour)
	buckets := makeOverviewBuckets(from, to)
	if len(buckets) != 3 || !buckets[1].From.Equal(from.Add(24*time.Hour)) || !buckets[2].To.Equal(to) || buckets[0].Total != 0 {
		t.Fatalf("buckets=%+v", buckets)
	}
	addOverviewBucket(&buckets[0], "completed", 2)
	addOverviewBucket(&buckets[1], "failed", 1)
	addOverviewBucket(&buckets[2], "unknown", 3)
	if buckets[0].Succeeded != 2 || buckets[1].Failed != 1 || buckets[2].Total != 3 || buckets[2].Succeeded != 0 {
		t.Fatalf("buckets=%+v", buckets)
	}
	if len(makeOverviewBuckets(from, from)) != 0 {
		t.Fatal("empty interval")
	}
}

func TestOverviewBucketsDatabaseCohort(t *testing.T) {
	f := newQueueFixture(t)
	q := overviewQuery()
	q.To = q.From.Add(49 * time.Hour)
	q.Size = 1
	f.task(t, "start", "start", q.From, map[string]any{"finalSnapshot": taskSnapshot("start", "completed", 1)})
	f.task(t, "boundary", "boundary", q.From.Add(24*time.Hour), map[string]any{"finalSnapshot": taskSnapshot("boundary", "failed", 1)})
	f.task(t, "last", "last", q.To.Add(-time.Nanosecond), nil)
	f.task(t, "outside", "outside", q.To, nil)
	result, err := f.store.ReadOverview(t.Context(), "owner", q)
	if err != nil {
		t.Fatal(err)
	}
	if result.Total != 3 || len(result.Items) != 1 || len(result.Buckets) != 3 || result.Buckets[0].Succeeded != 1 || result.Buckets[1].Failed != 1 || result.Buckets[2].Total != 1 || !result.Buckets[2].To.Equal(q.To) {
		t.Fatalf("result=%+v", result)
	}
	total := 0
	for _, bucket := range result.Buckets {
		total += bucket.Total
	}
	if total != result.Total {
		t.Fatalf("sum=%d total=%d", total, result.Total)
	}
	q.Page = 2
	next, err := f.store.ReadOverview(t.Context(), "owner", q)
	if err != nil || next.Total != 3 || next.Buckets[0].Total != result.Buckets[0].Total || next.Buckets[2].Total != result.Buckets[2].Total {
		t.Fatalf("next=%+v err=%v", next, err)
	}
}
