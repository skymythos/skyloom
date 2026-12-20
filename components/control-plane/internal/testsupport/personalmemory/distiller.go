package personalmemorytest

import (
	"context"
	"strings"

	memory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
	"github.com/google/uuid"
)

type nativeDistiller struct {
	store  store.Store
	source memory.Distiller
}

// NativeDistiller 包装测试提炼器并将其候选草稿持久化至统一分层 Store。
func NativeDistiller(s store.Store, source memory.Distiller) memory.Distiller {
	return nativeDistiller{store: s, source: source}
}

func (d nativeDistiller) Distill(ctx context.Context, request memory.DistillationRequest) ([]memory.CandidateDraft, error) {
	drafts, err := d.source.Distill(ctx, request)
	if err != nil {
		return nil, err
	}
	scope := store.Scope{Owner: request.Job.UserID, Kind: "personal"}.Normalize()
	if request.Target != nil {
		scope = request.Target.Normalize()
	}
	old, err := listAllDocs(ctx, d.store, scope)
	if err != nil {
		return nil, err
	}
	result := []memory.CandidateDraft{}
	for _, doc := range old {
		if doc.Metadata["test_delivery"] == request.Job.ID {
			result = append(result, memory.CandidateDraft{NativeID: doc.ID, Title: doc.Title, Content: doc.BodyMarkdown})
		}
	}
	if len(result) > 0 {
		return result, nil
	}
	for i, draft := range drafts {
		if id := matchingDraft(old, draft, request.Metadata["method_source"]); id != "" {
			drafts[i].NativeID = id
			continue
		}
		id := uuid.NewString()
		vpath := "topics/test-" + id + ".md"
		if strings.TrimSpace(draft.Title) == "" {
			draft.Title = draft.Content
		}
		saved, err := d.store.Upsert(ctx, store.UpsertCommand{
			Scope: scope,
			Actor: store.Actor{ID: request.Job.UserID, Role: "system"},
			Document: store.Document{
				ID:           id,
				Level:        store.LevelTopic,
				VirtualPath:  vpath,
				Title:        draft.Title,
				Type:         store.TypeMethod,
				Status:       store.StatusActive,
				Enabled:      true,
				BodyMarkdown: draft.Content,
				Metadata: map[string]any{
					"enabled":       true,
					"test_delivery": request.Job.ID,
					"method_source": request.Metadata["method_source"],
				},
			},
		})
		if err != nil {
			return nil, err
		}
		drafts[i].NativeID = saved.ID
	}
	return drafts, nil
}

func listAllDocs(ctx context.Context, s store.Store, scope store.Scope) ([]store.Document, error) {
	var all []store.Document
	cursor := ""
	for {
		page, err := s.ListPage(ctx, scope, store.ListQuery{
			Cursor:         cursor,
			Size:           store.DefaultListPageSize,
			IncludeExpired: true,
			IncludeHidden:  true,
		})
		if err != nil {
			return nil, err
		}
		all = append(all, page.Items...)
		if page.NextCursor == "" {
			return all, nil
		}
		cursor = page.NextCursor
	}
}

func matchingDraft(docs []store.Document, draft memory.CandidateDraft, source any) string {
	for _, doc := range docs {
		if doc.BodyMarkdown == draft.Content && doc.Metadata["method_source"] == source {
			return doc.ID
		}
	}
	return ""
}
