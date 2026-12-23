package interaction

import (
	"context"
	"errors"
	"time"
)

func (s *ItemService) checkScope(ctx context.Context, scope Scope) error {
	if !validScope(scope) {
		return ErrInvalid
	}
	return s.authorize(ctx, scope)
}
func (s *ItemService) GetItem(ctx context.Context, scope Scope, id string) (Item, error) {
	if !validText(id, 200) {
		return Item{}, ErrInvalid
	}
	if err := s.checkScope(ctx, scope); err != nil {
		return Item{}, err
	}
	item, err := s.store.GetStoredItem(ctx, scope.WorkspaceID, id)
	if err != nil {
		return Item{}, err
	}
	return s.readItem(ctx, scope, item)
}
func (s *ItemService) readItem(ctx context.Context, scope Scope, item Item) (Item, error) {
	if item.WorkspaceID != scope.WorkspaceID {
		return Item{}, ErrForbidden
	}
	source, ok := s.sources[item.SourceKind]
	if !ok {
		return Item{}, ErrUnavailable
	}
	if err := source.AuthorizeItem(ctx, scope, item); err != nil {
		if errors.Is(err, ErrNotFound) && item.State == "pending" {
			item.State = "invalidated"
			item.Actions = []Action{}
			item.ObservedAt = time.Now().UTC()
			if saveErr := s.store.UpsertItem(ctx, item); saveErr != nil {
				return Item{}, saveErr
			}
		}
		return Item{}, err
	}
	// 终态事实持久保留；避免源归档后已解决详情变成 404。
	if item.State != "pending" {
		item.Actions = []Action{}
		return item, nil
	}
	fresh, err := source.RefreshItem(ctx, item)
	if err != nil {
		item.Freshness = "stale"
		item.ViewRevision += ":stale"
		item.Actions = []Action{}
		return item, nil
	}
	if fresh.ItemID != item.ItemID || fresh.WorkspaceID != scope.WorkspaceID {
		return Item{}, ErrUnavailable
	}
	if err = s.store.UpsertItem(ctx, fresh); err != nil {
		return Item{}, err
	}
	return fresh, nil
}
func (s *ItemService) List(ctx context.Context, scope Scope, options ListOptions) (ItemPage, error) {
	if err := s.checkScope(ctx, scope); err != nil {
		return ItemPage{}, err
	}
	if options.Limit == 0 {
		options.Limit = 25
	}
	if options.Limit < 1 || options.Limit > 100 || len(options.TaskID) > 200 {
		return ItemPage{}, ErrInvalid
	}
	if options.Summary && options.TaskID == "" {
		if page, ok, err := s.listTaskSummary(ctx, scope, options); err != nil || ok {
			return page, err
		}
	}
	discoveryFailed := false
	if options.TaskID != "" {
		for _, source := range s.sources {
			if refresher, ok := source.(interface {
				RefreshResource(context.Context, Scope, string) error
			}); ok {
				if err := refresher.RefreshResource(ctx, scope, options.TaskID); err != nil {
					if errors.Is(err, ErrForbidden) || errors.Is(err, ErrNotFound) {
						return ItemPage{}, err
					}
					discoveryFailed = true
				}
			}
		}
	}
	items, next, err := s.store.ListStoredItems(ctx, scope.WorkspaceID, options)
	if err != nil {
		return ItemPage{}, err
	}
	page := ItemPage{Items: []Item{}, NextCursor: next, Coverage: "partial", AsOf: time.Now().UTC()}
	if discoveryFailed {
		page.Coverage = "stale"
	}
	for _, item := range items {
		current, err := s.readItem(ctx, scope, item)
		if errors.Is(err, ErrForbidden) || errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return ItemPage{}, err
		}
		if current.State != "pending" {
			continue
		}
		if current.Freshness == "stale" {
			page.Coverage = "stale"
		}
		if options.Summary && options.TaskID == "" {
			current.Actions = []Action{}
		}
		page.Items = append(page.Items, current)
	}
	page.KnownCount = len(page.Items)
	return page, nil
}

// SubmitDecision 是 Web 与 IM 审批共用的命令。渠道只负责把已核对的意图交到这里。
func (s *ItemService) SubmitDecision(ctx context.Context, intent Intent) (Receipt, error) {
	return s.SubmitItem(ctx, intent)
}

func (s *ItemService) SubmitItem(ctx context.Context, intent Intent) (Receipt, error) {
	if err := s.checkScope(ctx, intent.Scope); err != nil {
		return Receipt{}, err
	}
	// 持久路由不检查是否仍待处理；Service.Submit 先返回同键回执再验证新意图。
	item, err := s.store.GetStoredItem(ctx, intent.WorkspaceID, intent.ItemID)
	if err != nil {
		return Receipt{}, err
	}
	return s.operations.Submit(ctx, item.SourceKind, intent)
}
