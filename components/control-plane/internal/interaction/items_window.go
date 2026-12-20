package interaction

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"time"
)

type SummaryWindow struct {
	FullPages     int
	SmallPages    int
	KnownRevision string
}

func (w SummaryWindow) Valid(limit int) bool {
	if w.FullPages < 0 || w.FullPages > 20 || w.SmallPages < 0 || w.SmallPages > 100 {
		return false
	}
	return w.KnownRevision != "" && w.FullPages+w.SmallPages >= 2 && w.FullPages*5+w.SmallPages <= 100 && w.pageSize(0) == limit
}

func (w SummaryWindow) pageSize(offset int) int {
	if offset < w.FullPages*100 {
		return 100
	}
	return 20
}

func (store *PostgresItemStore) taskSummaryPage(ctx context.Context, scope Scope, source taskSummarySource, options ListOptions, revision string) (ItemPage, error) {
	query := options
	window := options.Window
	supported, ok := source.(interface{ SupportsSummaryWindow() bool })
	if options.Cursor == "" && window.Valid(options.Limit) && revision != "" && revision != window.KnownRevision && ok && supported.SupportsSummaryWindow() {
		query.Limit = window.FullPages*100 + window.SmallPages*20
	}
	items, next, err := store.readStoredRange(ctx, scope.WorkspaceID, query)
	if err != nil {
		return ItemPage{}, err
	}
	if len(items) <= options.Limit {
		return visibleSummaryPage(ctx, scope, source, items, next)
	}
	return window.read(ctx, scope, source, items, next)
}

func (w SummaryWindow) read(ctx context.Context, scope Scope, source taskSummarySource, items []Item, next string) (ItemPage, error) {
	var first ItemPage
	var cursor string
	for start := 0; start < len(items); start += 100 {
		end := min(start+100, len(items))
		batch, err := visibleSummaryPage(ctx, scope, source, items[start:end], "")
		if err != nil {
			return ItemPage{}, err
		}
		size := w.pageSize(start)
		for pos := start; pos < end; pos += size {
			boundary := min(pos+size, end)
			after := next
			if boundary < len(items) {
				after = encodeItemCursor(scope.WorkspaceID, "", items[boundary-1].ItemID)
			}
			page := batch
			page.Items, batch.Items = takeVisible(batch.Items, items[pos:boundary])
			page.KnownCount = len(page.Items)
			page.NextCursor = after
			if pos == 0 {
				first = page
			}
			digest, err := page.SummaryDigest(scope, cursor, size)
			if err != nil {
				return ItemPage{}, err
			}
			first.WindowDigests = append(first.WindowDigests, digest)
			cursor = after
		}
	}
	return first, nil
}

func takeVisible(visible, raw []Item) ([]Item, []Item) {
	n := 0
	for _, item := range raw {
		if n < len(visible) && item.ItemID == visible[n].ItemID {
			n++
		}
	}
	return visible[:n:n], visible[n:]
}

func (page ItemPage) SummaryDigest(scope Scope, cursor string, limit int) (string, error) {
	page.AsOf = time.Time{}
	page.Items = slices.Clone(page.Items)
	for i := range page.Items {
		page.Items[i].ObservedAt = time.Time{}
	}
	data, err := json.Marshal([]any{"approval-page-v1", scope, cursor, limit, page})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}
