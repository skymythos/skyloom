package application

import (
	"context"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/taskqueue"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type overviewStoreFixture struct {
	calls int
	owner string
}

func (f *overviewStoreFixture) ReadOverview(_ context.Context, owner string, _ taskqueue.OverviewQuery) (taskqueue.Overview, error) {
	f.calls++
	f.owner = owner
	return taskqueue.Overview{}, nil
}
func TestWorkOverviewRechecksLiveIdentity(t *testing.T) {
	t.Parallel()
	authority, resolver, _, _, _ := autoAuthorityFixture()
	store := &overviewStoreFixture{}
	s := workOverviewService{authority: authority, store: store}
	q := taskqueue.OverviewQuery{Query: taskqueue.Query{WorkspaceID: "ws", Page: 1, Size: 20}, From: time.Now().Add(-time.Hour), To: time.Now()}
	if _, err := s.ReadWorkOverview(t.Context(), resolver.principal, q); err != nil || store.owner != resolver.principal.SubjectID {
		t.Fatalf("owner=%s err=%v", store.owner, err)
	}
	for _, p := range []identity.Principal{{SubjectID: "another"}, {SubjectID: resolver.principal.SubjectID, Kind: identity.UserKindService}} {
		before := store.calls
		if _, err := s.ReadWorkOverview(t.Context(), p, q); err == nil || store.calls != before {
			t.Fatalf("unauthorized read %v", err)
		}
	}
}
