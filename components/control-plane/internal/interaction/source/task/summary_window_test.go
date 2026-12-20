package tasksource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/interaction"
)

type changingSummaryBackend struct {
	*batchSummaryBackend
	changeAt int
	deny     bool
}

func (b *changingSummaryBackend) InteractionTaskGenerations(ctx context.Context, user, workspace string, ids []string) (map[string]uint64, error) {
	generations, err := b.batchSummaryBackend.InteractionTaskGenerations(ctx, user, workspace, ids)
	if b.changeAt == b.calls {
		if b.deny {
			return nil, interaction.ErrForbidden
		}
		b.revision = "changed"
	}
	return generations, err
}

func TestTaskSummaryWindowVerifiesEveryPageBeforeReuse(t *testing.T) {
	source, backend, store, _, service, item, _ := fixture(t)
	ctx := t.Context()
	port := &changingSummaryBackend{batchSummaryBackend: &batchSummaryBackend{summaryBackend: &summaryBackend{taskBackend: backend, revision: "initial"}}}
	source.tasks = port
	scope := intent(item).Scope
	for i := range 205 {
		current := item
		current.ItemID = fmt.Sprintf("summary-%03d", i)
		if i%7 == 0 {
			current.SourceRef.ExecutionGeneration--
		}
		if err := store.UpsertItem(ctx, current); err != nil {
			t.Fatal(err)
		}
	}
	opts := interaction.ListOptions{Limit: 100, Summary: true, Window: interaction.SummaryWindow{FullPages: 3, KnownRevision: strings.Repeat("a", 64)}}
	read := func(q interaction.ListOptions) interaction.ItemPage {
		t.Helper()
		page, err := service.List(ctx, scope, q)
		if err != nil {
			t.Fatal(err)
		}
		return page
	}
	first := read(opts)
	if len(first.WindowDigests) != 3 || port.calls != 3 || port.ids != 206 || len(first.Items) >= 100 || first.NextCursor == "" || port.executionReads != 0 {
		t.Fatalf("window=%d calls=%d rows=%d visible=%d", len(first.WindowDigests), port.calls, port.ids, len(first.Items))
	}
	data, err := json.Marshal(first)
	if err != nil || strings.Contains(string(data), first.WindowDigests[1]) {
		t.Fatalf("window exposed in body: %v", err)
	}
	t.Run("matching pages use raw cursor boundaries", func(t *testing.T) {
		cursor := ""
		for i, want := range first.WindowDigests {
			page := read(interaction.ListOptions{Summary: true, Cursor: cursor, Limit: 100})
			got, digestErr := page.SummaryDigest(scope, cursor, 100)
			if digestErr != nil || got != want || page.SnapshotVersion != first.SnapshotVersion {
				t.Fatalf("page %d digest disagrees: %v", i, digestErr)
			}
			cursor = page.NextCursor
		}
		if cursor != "" {
			t.Fatal("unexpected extra page")
		}
	})
	t.Run("unchanged and unsupported windows read only one page", func(t *testing.T) {
		for _, change := range []func(*interaction.ListOptions){
			func(q *interaction.ListOptions) { q.Window.KnownRevision = first.SnapshotVersion },
			func(q *interaction.ListOptions) { q.Window.FullPages = 21 },
			func(q *interaction.ListOptions) { q.Limit = 20 },
			func(q *interaction.ListOptions) { q.Cursor = first.NextCursor },
			func(q *interaction.ListOptions) { q.Window.KnownRevision = "" },
		} {
			q := opts
			change(&q)
			before := port.calls
			if page := read(q); len(page.WindowDigests) != 0 || port.calls != before+1 {
				t.Fatal("unexpected deep read")
			}
		}
	})
	t.Run("mixed and small pages preserve raw cursors with one authorization per hundred rows", func(t *testing.T) {
		for _, tc := range []struct {
			full, small, limit, pages int
		}{{0, 11, 20, 11}, {1, 6, 100, 7}, {2, 1, 100, 3}, {0, 7, 20, 7}, {1, 4, 100, 5}} {
			q := opts
			q.Limit = tc.limit
			q.Window.FullPages, q.Window.SmallPages = tc.full, tc.small
			before := port.calls
			page := read(q)
			if got := port.calls - before; got != tc.full+(tc.small+4)/5 || len(page.WindowDigests) != tc.pages {
				t.Fatalf("window %+v: calls %d, digests %d", q.Window, got, len(page.WindowDigests))
			}
			var cursor string
			for i, want := range page.WindowDigests {
				size := 20
				if i < tc.full {
					size = 100
				}
				single := read(interaction.ListOptions{Summary: true, Limit: size, Cursor: cursor})
				got, err := single.SummaryDigest(scope, cursor, size)
				if err != nil || got != want || single.SnapshotVersion != page.SnapshotVersion {
					t.Fatalf("window %+v: page %d differs from individual read: %v", q.Window, i, err)
				}
				cursor = single.NextCursor
			}
		}
	})
	t.Run("only the changed group has a different proof", func(t *testing.T) {
		changed := item
		changed.ItemID = "summary-202"
		changed.Title = "重新验收"
		changed.ObservedAt = changed.ObservedAt.Add(time.Second)
		if writeErr := store.UpsertItem(ctx, changed); writeErr != nil {
			t.Fatal(writeErr)
		}
		q := opts
		q.Window.KnownRevision = first.SnapshotVersion
		page := read(q)
		if len(page.WindowDigests) != 3 || !slices.Equal(first.WindowDigests[:2], page.WindowDigests[:2]) || first.WindowDigests[2] == page.WindowDigests[2] || page.SnapshotVersion == first.SnapshotVersion {
			t.Fatal("deep edit did not change exactly one digest")
		}
	})
	t.Run("inconsistent revision disables all proofs", func(t *testing.T) {
		port.changeAt = port.calls + 2
		page := read(opts)
		if page.SnapshotVersion != "" || len(page.WindowDigests) != 0 {
			t.Fatal("mixed revision window reusable")
		}
	})
	t.Run("authorization failure discards all pages", func(t *testing.T) {
		port.changeAt, port.deny = port.calls+2, true
		page, readErr := service.List(ctx, scope, opts)
		if !errors.Is(readErr, interaction.ErrForbidden) || len(page.Items) > 0 || len(page.WindowDigests) > 0 {
			t.Fatalf("revoked page=%+v err=%v", page, readErr)
		}
	})
}
