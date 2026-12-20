package rolememory

import (
	"context"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
)

type EntryPage = store.ResultPage[Entry]

func (s *Store) Page(ctx context.Context, p identity.Principal, scope Scope, query projectmemory.PageQuery) (EntryPage, error) {
	owner, err := admitPrincipal(p)
	if err != nil {
		return EntryPage{}, err
	}
	if err = scope.validateFor(owner, s.groups != nil); err != nil {
		return EntryPage{}, err
	}
	storage, err := s.prepare(ctx, p, ActionRead, scope)
	if err != nil {
		return EntryPage{}, err
	}
	pager, ok := s.backend.(projectmemory.Pager)
	if !ok {
		return EntryPage{}, ErrUnavailable
	}
	page, err := pager.PageProjectMemories(ctx, storage, query)
	if err != nil {
		return EntryPage{}, mapBackendError(err)
	}
	result := EntryPage{Items: []Entry{}, NextCursor: page.NextCursor}
	for _, row := range page.Items {
		entry, err := projectEntry(scope, storage, row)
		if err != nil {
			return EntryPage{}, err
		}
		result.Items = append(result.Items, entry)
	}
	return result, nil
}
