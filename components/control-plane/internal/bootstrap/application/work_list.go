package application

import (
	"context"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/nativereport"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func (a *roleAutoRuntime) ListWorks(ctx context.Context, p identity.Principal, q nativereport.ListQuery) (nativereport.Page, error) {
	if a.reports == nil || p.IsService() || !q.Valid() {
		return nativereport.Page{}, nativereport.ErrInvalid
	}
	live, err := a.authority.owner(ctx, p.SubjectID, q.WorkspaceID)
	if err != nil {
		return nativereport.Page{}, err
	}
	return a.reports.store.List(ctx, live.SubjectID, q)
}
