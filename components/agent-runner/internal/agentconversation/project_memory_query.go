package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
)

func (s *Store) pageProjectMemories(ctx context.Context, tx *sql.Tx, q api.Request) (projectmemory.Page, error) {
	if _, err := s.project(ctx, tx, q.WorkspaceID, q.ProjectID, true); err != nil {
		return projectmemory.Page{}, err
	}
	var query projectmemory.PageQuery
	if json.Unmarshal(q.Value, &query) != nil {
		return projectmemory.Page{}, ErrInvalid
	}
	pager, ok := s.projectMemoryBackend().(projectmemory.Pager)
	if !ok {
		return projectmemory.Page{}, ErrUnavailable
	}
	page, err := pager.PageProjectMemories(ctx, projectMemoryScope(s.owner, q.WorkspaceID, q.ProjectID), query)
	if err != nil {
		return projectmemory.Page{}, mapProjectMemoryBackendError(err)
	}
	for i := range page.Items {
		page.Items[i].SourceStatus, err = s.projectMemorySourceStatus(ctx, tx, q.WorkspaceID, page.Items[i])
		if err != nil {
			return projectmemory.Page{}, err
		}
	}
	return page, nil
}

func (s *Store) exactProjectMemory(ctx context.Context, backend projectmemory.Backend, scope projectmemory.Scope, request api.ProjectMemoryRecallRequest) ([]api.ProjectMemory, error) {
	out := []api.ProjectMemory{}
	if request.ExactTitle == "" {
		return out, nil
	}
	pager, ok := backend.(projectmemory.Pager)
	if !ok {
		return nil, ErrUnavailable
	}
	cursor := ""
	for {
		page, err := pager.PageProjectMemories(ctx, scope, projectmemory.PageQuery{
			Cursor:       cursor,
			Size:         32,
			State:        "enabled",
			Query:        request.ExactTitle,
			ExactContent: request.ExactContent,
		})
		if err != nil {
			return nil, err
		}
		for _, item := range page.Items {
			if item.Title == request.ExactTitle && item.Content == request.ExactContent {
				return append(out, item), nil
			}
		}
		if page.NextCursor == "" {
			return out, nil
		}
		cursor = page.NextCursor
	}
}
