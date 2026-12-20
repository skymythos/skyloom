package employeelearning

import (
	"context"
	"errors"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
	"github.com/google/uuid"
)

func (s *Service) findExperience(ctx context.Context, p iam.Principal, emp, id string) (store.Document, error) {
	if _, err := uuid.Parse(id); err == nil {
		doc, err := s.cfg.Memory.GetByAgent(ctx, p.SubjectID, emp, "employee", id)
		if err == nil || !errors.Is(err, store.ErrNotFound) && !errors.Is(err, store.ErrForbidden) {
			return doc, err
		}
	}
	cursor := ""
	for {
		page, err := s.cfg.Memory.ListAgentPage(ctx, p.SubjectID, emp, "employee", store.ListQuery{
			Cursor:         cursor,
			Size:           store.DefaultListPageSize,
			IncludeExpired: true,
			IncludeHidden:  true,
			Filters:        map[string]any{"origin_id": id},
		})
		if err != nil {
			return store.Document{}, err
		}
		for _, doc := range page.Items {
			if doc.Metadata["origin_id"] == id {
				return doc, nil
			}
		}
		if page.NextCursor == "" {
			return store.Document{}, store.ErrNotFound
		}
		cursor = page.NextCursor
	}
}

func (s *Service) ExperienceHistory(ctx context.Context, p iam.Principal, q employee.ExperienceQuery) (employee.ExperienceHistoryPage, error) {
	out := employee.ExperienceHistoryPage{Items: []employee.ExperienceHistoryEntry{}}
	if q.EntryID == "" || !validExperienceQuery(q) || q.Query != "" {
		return out, employee.ErrInvalid
	}
	doc, err := s.authorizedHistoryEntry(ctx, p, q)
	if err != nil {
		return out, nativeMemoryError(err)
	}
	page, err := s.cfg.Memory.HistoryPage(ctx, doc.Scope, doc.ID, q.Cursor, q.Size)
	if err != nil {
		return out, nativeMemoryError(err)
	}
	for _, item := range page.Items {
		content := item.NewMarkdown
		out.Items = append(out.Items, employee.ExperienceHistoryEntry{
			ID:        item.ID,
			Content:   &content,
			Event:     item.Event,
			Revision:  item.Revision,
			UpdatedAt: item.CreatedAt,
		})
	}
	out.NextCursor = page.NextCursor
	return out, nil
}

func (s *Service) authorizedHistoryEntry(ctx context.Context, p iam.Principal, q employee.ExperienceQuery) (store.Document, error) {
	if err := s.audience(ctx, p, q.ExecutionScope); err != nil {
		return store.Document{}, nativeMemoryError(err)
	}
	if err := s.access(ctx, p, q.EmployeeID, q.WorkspaceID); err != nil {
		return store.Document{}, nativeMemoryError(err)
	}
	doc, err := s.findExperience(ctx, p, q.EmployeeID, q.EntryID)
	if err != nil {
		return store.Document{}, nativeMemoryError(err)
	}
	q.EntryID = doc.ID
	row, err := experienceRow(doc)
	if err != nil {
		return store.Document{}, nativeMemoryError(err)
	}
	values, err := s.filterExperience(ctx, p, q, true, []api.ProjectMemory{row})
	if err != nil {
		return store.Document{}, nativeMemoryError(err)
	}
	if len(values) == 0 {
		return store.Document{}, employee.ErrNotFound
	}
	return doc, nil
}
