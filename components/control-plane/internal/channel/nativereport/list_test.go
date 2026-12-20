package nativereport

import (
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
)

func TestWorkListUsesOwnerScopeAndLatestReport(t *testing.T) {
	f := newReportFixture(t)
	v, err := f.service.Publish(t.Context(), f.scope, f.input)
	if err != nil {
		t.Fatal(err)
	}
	q := ListQuery{WorkspaceID: "ws", Page: 1, Size: 20, Query: f.input.Title, State: "active"}
	page, err := f.store.List(t.Context(), "owner", q)
	if err != nil || page.Total != 1 || len(page.Works) != 1 || page.Works[0].ID != v.RootID || page.Works[0].Report.ID != v.ID || page.Works[0].Report.DeliveryState != "pending" {
		t.Fatalf("page=%+v %v", page, err)
	}
	page, err = f.store.List(t.Context(), "another", q)
	if err != nil || page.Total != 0 {
		t.Fatalf("owner data leaked: %+v %v", page, err)
	}
	q.Page = 2
	page, err = f.store.List(t.Context(), "owner", q)
	if err != nil || page.Total != 1 || len(page.Works) != 0 {
		t.Fatalf("pagination: %+v %v", page, err)
	}
	q.State = "invalid"
	if _, err = f.store.List(t.Context(), "owner", q); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}

func TestWorkTitleExistsBeforeReportAndNoReportDoesNotHideWork(t *testing.T) {
	f := newReportFixture(t)
	page, err := f.store.List(t.Context(), "owner", ListQuery{WorkspaceID: "ws", Page: 1, Size: 1})
	if err != nil || page.Total != 0 || len(page.Works) != 0 {
		t.Fatalf("internal coordination root became a business work: %+v %v", page, err)
	}
	if err := f.store.Title(t.Context(), f.scope.RootID, "持续调研"); err != nil {
		t.Fatal(err)
	}
	page, err = f.store.List(t.Context(), "owner", ListQuery{WorkspaceID: "ws", Page: 1, Size: 1})
	if err != nil || page.Total != 1 || page.Works[0].Report != nil || page.Works[0].Title != "持续调研" {
		t.Fatalf("work=%+v %v", page, err)
	}
	if err = f.store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// 已有标题的 Work 仍可通过 ID 找回；搜索不扩大工作区、用户或群阅读范围。
func TestWorkListSearchByIDAndTitleKeepsAuthorizationAndPagination(t *testing.T) {
	f := newReportFixture(t)
	if err := f.store.Title(t.Context(), f.scope.RootID, "Title 100%_Match"); err != nil {
		t.Fatal(err)
	}
	otherID := openDirectSearchWork(t, f)
	q := ListQuery{WorkspaceID: "ws", Page: 1, Size: 1}
	page, err := f.store.List(t.Context(), "owner", q)
	if err != nil || page.Total != 2 || len(page.Works) != 1 {
		t.Fatalf("unfiltered pagination: %+v %v", page, err)
	}
	for _, query := range []string{f.scope.RootID, "100%_match"} {
		q.Query = query
		page, err = f.store.List(t.Context(), "owner", q)
		if err != nil || page.Total != 1 || len(page.Works) != 1 || page.Works[0].ID != f.scope.RootID {
			t.Fatalf("query=%q page=%+v err=%v", query, page, err)
		}
	}
	q.Query = "100%_other"
	page, err = f.store.List(t.Context(), "owner", q)
	if err != nil || page.Total != 0 {
		t.Fatalf("literal query: %+v %v", page, err)
	}
	assertWorkSearchIsolation(t, f, otherID)
}

func openDirectSearchWork(t *testing.T, f reportFixture) string {
	t.Helper()
	repo, err := collaborationrun.NewPostgresRepository(f.store.Pool)
	if err != nil {
		t.Fatal(err)
	}
	proof := collaborationrun.RootProof{Source: collaborationrun.SourceWebTurn, OrganizationID: "org", OwnerUserID: "owner", WorkspaceID: "ws", ConversationID: "other-conv", TurnID: "other-turn", MessageID: "other-message", RootRequestKey: "other-root", ProofDigest: "other-proof", CoordinatorID: "fusion-bot", Project: collaborationrun.ProjectRef{Authority: collaborationrun.ProjectConversationWorkspace, ID: "other-conv"}, Audience: collaborationrun.Audience{Kind: collaborationrun.AudienceDirect, ID: "owner"}}
	other, _, err := repo.OpenRoot(t.Context(), collaborationrun.OpenRootInput{BudgetMode: collaborationrun.BudgetNone, ContractVersion: collaborationrun.ContractFusionBot, CoordinatorSessionID: "other-conv", Proof: proof})
	if err != nil {
		t.Fatal(err)
	}
	if err = f.store.Title(t.Context(), other.ID, "另一个 Work"); err != nil {
		t.Fatal(err)
	}
	return other.ID
}

func assertWorkSearchIsolation(t *testing.T, f reportFixture, otherID string) {
	t.Helper()
	q := ListQuery{WorkspaceID: "ws", Page: 1, Size: 1, Query: f.scope.RootID}
	for _, scope := range []struct{ owner, workspace string }{{"another", "ws"}, {"owner", "other-workspace"}} {
		q.WorkspaceID = scope.workspace
		page, err := f.store.List(t.Context(), scope.owner, q)
		if err != nil || page.Total != 0 || len(page.Works) != 0 {
			t.Fatalf("scope=%+v page=%+v err=%v", scope, page, err)
		}
	}
	if _, err := f.store.Pool.Exec(t.Context(), `UPDATE fusion_group_members SET can_read=false WHERE group_id=$1 AND user_id='owner'`, f.scope.GroupID); err != nil {
		t.Fatal(err)
	}
	q.WorkspaceID = "ws"
	page, err := f.store.List(t.Context(), "owner", q)
	if err != nil || page.Total != 0 {
		t.Fatalf("revoked group access: %+v %v", page, err)
	}
	q.Query = ""
	page, err = f.store.List(t.Context(), "owner", q)
	if err != nil || page.Total != 1 || len(page.Works) != 1 || page.Works[0].ID != otherID {
		t.Fatalf("unaffected direct Work: %+v %v", page, err)
	}
	if _, err = f.store.Pool.Exec(t.Context(), `DROP TABLE fusion_work_presentations`); err != nil {
		t.Fatal(err)
	}
	if _, err = f.store.List(t.Context(), "owner", q); err == nil {
		t.Fatal("query failure returned a successful empty list")
	}

}
