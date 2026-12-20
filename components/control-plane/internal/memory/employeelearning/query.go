package employeelearning

import (
	"context"
	"errors"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
)

func (s *Service) pageExperience(ctx context.Context, p iam.Principal, q employee.ExperienceQuery) (employee.ExperiencePage, error) {
	if err := s.audience(ctx, p, q.ExecutionScope); err != nil {
		return employee.ExperiencePage{}, err
	}
	if err := s.access(ctx, p, q.EmployeeID, q.WorkspaceID); err != nil {
		return employee.ExperiencePage{}, err
	}
	if !validExperienceQuery(q) {
		return employee.ExperiencePage{}, employee.ErrInvalid
	}
	query, err := (projectmemory.PageQuery{Cursor: q.Cursor, Size: q.Size, Query: q.Query}).Normalize()
	if err != nil {
		return employee.ExperiencePage{}, employee.ErrInvalid
	}
	q.Query = query.Query
	if q.EntryID != "" {
		return s.experienceEntryPage(ctx, p, q)
	}

	runtimeUnavailable := false
	page, err := store.ReadPage(query.Cursor, query.Size, func(cursor string, size int) (store.ResultPage[store.Document], error) {
		return s.cfg.Memory.ListAgentPage(ctx, p.SubjectID, q.EmployeeID, "employee", store.ListQuery{
			Cursor:         cursor,
			Size:           size,
			IncludeExpired: true,
			IncludeHidden:  true,
		})
	}, func(doc store.Document) (employee.Experience, bool, error) {
		value, keep, pageErr := s.projectExperiencePage(ctx, p, q, doc)
		if errors.Is(pageErr, employee.ErrSourceRuntimeUnavailable) {
			runtimeUnavailable = true
			return employee.Experience{}, false, nil
		}
		return value, keep, pageErr
	})
	err = nativeMemoryError(err)
	out := employee.ExperiencePage{Items: page.Items, NextCursor: page.NextCursor, HasMore: page.NextCursor != ""}
	if runtimeUnavailable {
		out.UnavailableSources = []string{employee.PersonalSandboxSource}
	}
	return out, err
}

func (s *Service) projectExperiencePage(ctx context.Context, p iam.Principal, q employee.ExperienceQuery, doc store.Document) (employee.Experience, bool, error) {
	if doc.Scope.Kind != "employee" || doc.Level == store.LevelCore || doc.Metadata["stage"] == "pending" {
		return employee.Experience{}, false, nil
	}
	row, err := experienceRow(doc)
	if errors.Is(err, employee.ErrNotReady) {
		return employee.Experience{}, false, nil
	}
	if err != nil {
		return employee.Experience{}, false, err
	}
	values, err := s.filterExperience(ctx, p, q, false, []api.ProjectMemory{row})
	if err != nil || len(values) == 0 {
		return employee.Experience{}, false, err
	}
	value := values[0].Experience
	matched := q.Query == "" || strings.Contains(strings.ToLower(value.Title+"\n"+value.Content), strings.ToLower(q.Query))
	return value, matched, nil
}

func nativeMemoryError(err error) error {
	switch {
	case errors.Is(err, store.ErrInvalid):
		return employee.ErrInvalid
	case errors.Is(err, store.ErrForbidden):
		return employee.ErrForbidden
	case errors.Is(err, store.ErrNotFound):
		return employee.ErrNotFound
	case errors.Is(err, store.ErrUnavailable):
		return errors.Join(employee.ErrUnavailable, err)
	default:
		return err
	}
}

func validExperienceQuery(q employee.ExperienceQuery) bool {
	if q.Scope != "" && q.Scope != "personal" && q.Scope != "workspace" && q.Scope != "project" {
		return false
	}
	if q.Kind != "" && q.Kind != "instruction" && q.Kind != "method" {
		return false
	}
	switch q.State {
	case "", "active", "candidate", "counterexample", "excluded":
		return true
	default:
		return false
	}
}

func (s *Service) experienceEntryPage(ctx context.Context, p iam.Principal, q employee.ExperienceQuery) (employee.ExperiencePage, error) {
	out := employee.ExperiencePage{Items: []employee.Experience{}}
	doc, err := s.findExperience(ctx, p, q.EmployeeID, q.EntryID)
	if errors.Is(err, store.ErrNotFound) {
		return out, nil
	}
	if err != nil {
		return out, nativeMemoryError(err)
	}
	q.EntryID = doc.ID
	value, keep, err := s.projectExperiencePage(ctx, p, q, doc)
	if err != nil {
		return out, nativeMemoryError(err)
	}
	if keep {
		out.Items = append(out.Items, value)
	}
	return out, nil
}
