package personalmemory

import (
	"context"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
)

// HistoryEntry 只包含原生事件与正文，不把当前画像、来源或验证状态伪装为历史值。
type HistoryEntry struct {
	ID        string    `json:"id"`
	Revision  uint64    `json:"revision"`
	Content   string    `json:"content"`
	Event     string    `json:"event"`
	UpdatedAt time.Time `json:"updatedAt"`
}
type HistoryPage = store.ResultPage[HistoryEntry]

func (s *service) HistoryPage(ctx context.Context, p identity.Principal, id, cursor string, size int) (HistoryPage, error) {
	if _, err := s.GetMemory(ctx, p, id); err != nil {
		return HistoryPage{}, err
	}
	repository, ok := s.repository.(interface {
		HistoryPage(context.Context, string, string, string, int) (HistoryPage, error)
	})
	if !ok {
		return HistoryPage{}, ErrUnavailable
	}
	return repository.HistoryPage(ctx, p.SubjectID, id, cursor, size)
}

func (r *StoreRepository) HistoryPage(ctx context.Context, user, id, cursor string, size int) (HistoryPage, error) {
	page, err := r.store.HistoryPage(ctx, personalScope(user), id, cursor, size)
	if err != nil {
		return HistoryPage{}, storeError(err)
	}
	result := HistoryPage{Items: []HistoryEntry{}, NextCursor: page.NextCursor}
	for _, row := range page.Items {
		result.Items = append(result.Items, HistoryEntry{
			ID:        row.ID,
			Revision:  projectmemory.RevisionTime(row.CreatedAt),
			Content:   row.NewMarkdown,
			Event:     row.Event,
			UpdatedAt: row.CreatedAt,
		})
	}
	return result, nil
}
