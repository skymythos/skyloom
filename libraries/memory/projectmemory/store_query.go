package projectmemory

import (
	"context"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
)

// PageProjectMemories 在 store.Store 游标上分页筛选管理条件。
func (b *StoreBackend) PageProjectMemories(ctx context.Context, scope Scope, query PageQuery) (Page, error) {
	query, err := query.Normalize()
	if err != nil || !validMemoryNamespace(scope) {
		return Page{}, ErrInvalid
	}
	if query.Cursor == "" && query.ID != "" {
		return b.pageByID(ctx, scope, query)
	}
	stScope := StoreScope(scope)
	level := store.LevelTopic
	var filters map[string]any
	if query.ExactContent != "" {
		filters = map[string]any{"fusion_exact": exactMemoryDigest(query.Query, query.ExactContent)}
	}
	result, err := store.ReadPage(query.Cursor, query.Size, func(cursor string, size int) (store.ResultPage[store.Document], error) {
		return b.store.ListPage(ctx, stScope, store.ListQuery{
			Cursor:         cursor,
			Size:           size,
			Level:          &level,
			IncludeHidden:  true,
			IncludeExpired: true,
			Filters:        filters,
		})
	}, func(doc store.Document) (api.ProjectMemory, bool, error) {
		value, convErr := projectEntry(scope, doc)
		if convErr != nil {
			return value, false, convErr
		}
		return value, doc.Status == store.StatusActive && query.Matches(value.ID, value.Title, value.Content, value.Disabled), nil
	})
	return Page{Items: result.Items, NextCursor: result.NextCursor}, mapStoreError(err)
}

func (b *StoreBackend) pageByID(ctx context.Context, scope Scope, query PageQuery) (Page, error) {
	doc, found, err := b.find(ctx, scope, query.ID)
	if err != nil {
		return Page{}, err
	}
	if !found {
		return Page{Items: []api.ProjectMemory{}}, nil
	}
	value, err := projectEntry(scope, doc)
	if err != nil {
		return Page{}, err
	}
	if !query.Matches(value.ID, value.Title, value.Content, value.Disabled) {
		return Page{Items: []api.ProjectMemory{}}, nil
	}
	return Page{Items: []api.ProjectMemory{value}}, nil
}
