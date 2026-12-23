package application

import (
	"errors"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/taskqueue"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"testing"
	"time"
)

func TestWorkMergeRequestsRecheckAuthorityBeforeSourceOrCredential(t *testing.T) {
	t.Parallel()
	authority, resolver, _, _, _ := autoAuthorityFixture()
	now := time.Now()
	q := taskqueue.MergeRequestQuery{WorkspaceID: "ws", From: now.Add(-time.Hour), To: now, Page: 1, Size: 20}
	for _, tc := range []struct {
		p    identity.Principal
		q    taskqueue.MergeRequestQuery
		want error
	}{{resolver.principal, taskqueue.MergeRequestQuery{}, taskqueue.ErrInvalid}, {identity.Principal{SubjectID: "other"}, q, collaborationrun.ErrForbidden}, {identity.Principal{SubjectID: resolver.principal.SubjectID, Kind: identity.UserKindService}, q, collaborationrun.ErrForbidden}} {
		_, err := (workMergeRequestService{authority: authority}).ReadWorkMergeRequests(t.Context(), tc.p, tc.q)
		if !errors.Is(err, tc.want) {
			t.Fatalf("authorization reached source/credential: %v want %v", err, tc.want)
		}
	}
	resolver.err = errors.New("identity unavailable")
	_, err := (workMergeRequestService{authority: authority}).ReadWorkMergeRequests(t.Context(), resolver.principal, q)
	if !errors.Is(err, collaborationrun.ErrAuthorityDependency) {
		t.Fatal(err)
	}
}
