package personalmemory

import (
	"context"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
)

type MemoryQuery struct {
	projectmemory.PageQuery
	Category string `json:"category,omitempty"`
}

type MemoryPage = store.ResultPage[Memory]

type MemoryPager interface {
	PageMemories(context.Context, string, MemoryQuery, func(Memory) (bool, error)) (MemoryPage, error)
}

func (s *service) GetMemory(ctx context.Context, p identity.Principal, id string) (Memory, error) {
	user, err := requireUser(p)
	if err != nil {
		return Memory{}, err
	}
	value, err := s.repository.GetMemory(ctx, user, id)
	if err != nil {
		return Memory{}, err
	}
	allowed, err := s.readableMemory(ctx, p, value)
	if err != nil {
		return Memory{}, err
	}
	if !allowed {
		return Memory{}, ErrForbidden
	}
	return value, nil
}

// PageMemories 查询已授权个人记忆的一页，筛选发生在服务端并继续跳过不可见原生记录。
func (s *service) PageMemories(ctx context.Context, principal identity.Principal, query MemoryQuery) (MemoryPage, error) {
	user, err := requireUser(principal)
	if err != nil {
		return MemoryPage{}, err
	}
	query.PageQuery, err = query.Normalize()
	if err != nil {
		return MemoryPage{}, err
	}
	if query.Category != "" && query.Category != "universal" && !validCategory(Category(query.Category)) {
		return MemoryPage{}, ErrInvalid
	}
	pager, ok := s.repository.(MemoryPager)
	if !ok {
		return MemoryPage{}, ErrUnavailable
	}
	return pager.PageMemories(ctx, user, query, func(value Memory) (bool, error) { return s.readableMemory(ctx, principal, value) })
}

func (r *StoreRepository) PageMemories(ctx context.Context, user string, query MemoryQuery, authorize func(Memory) (bool, error)) (MemoryPage, error) {
	result, err := store.ReadPage(query.Cursor, query.Size, func(cursor string, size int) (store.ResultPage[store.Document], error) {
		return r.store.ListPage(ctx, personalScope(user), store.ListQuery{
			Cursor:         cursor,
			Size:           size,
			IncludeExpired: true,
			IncludeHidden:  true,
		})
	}, func(doc store.Document) (Memory, bool, error) {
		if doc.Level == store.LevelCore || doc.Metadata["stage"] == "pending" {
			return Memory{}, false, nil
		}
		value, err := fromDocument(user, doc)
		if err != nil {
			return Memory{}, false, err
		}
		category := query.Category == "" || query.Category == string(value.Category) || query.Category == "universal" && value.Category != CategoryIdentityGoal
		keep := category && query.Matches(value.ID, value.Title, value.Content, !value.Enabled)
		if !keep {
			return value, false, nil
		}
		allowed, err := authorize(value)
		return value, allowed, err
	})
	return result, storeError(err)
}
