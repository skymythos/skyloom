package flowdesign

import (
	"errors"
	"fmt"
	"testing"
	"time"

	workflowschema "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/schema/workflow"

	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	planningstore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/store"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresPromotion(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	flows, err := flowregistry.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	snapshots, err := planningstore.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = workflowschema.Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	promoter := NewPostgresPromotion(pool, flows, snapshots)
	workspaceID := fmt.Sprintf("promotion-pg-%x", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _ = pool.Exec(t.Context(), `DELETE FROM workflow_generated_flow_snapshots WHERE workspace_id=$1`, workspaceID)
		_, _ = pool.Exec(t.Context(), `DELETE FROM workflow_flow_definitions WHERE workspace_id=$1`, workspaceID)
	})
	snapshot := generatedSnapshotForWorkspace(t, workspaceID, true)
	saved, err := snapshots.SaveGenerated(t.Context(), snapshot)
	if err != nil || saved.Approved {
		t.Fatalf("SaveGenerated()=%#v,%v", saved, err)
	}
	if _, err = promoter.PromoteGenerated(t.Context(), PromoteRequest{WorkspaceID: workspaceID, TaskID: snapshot.TaskID, Revision: snapshot.Revision, ExpectedSHA256: snapshot.SHA256, Name: "promoted-flow", Title: "Promoted flow"}); !errors.Is(err, planningstore.ErrApprovalRequired) {
		t.Fatalf("unapproved promotion=%v", err)
	}
	approved, err := snapshots.ApproveGenerated(t.Context(), planningstore.ApproveRequest{WorkspaceID: workspaceID, TaskID: snapshot.TaskID, Revision: snapshot.Revision, ExpectedSHA256: snapshot.SHA256, ApprovedBy: "reviewer"})
	if err != nil || !approved.Approved {
		t.Fatalf("ApproveGenerated()=%#v,%v", approved, err)
	}
	promoted, err := promoter.PromoteGenerated(t.Context(), PromoteRequest{WorkspaceID: workspaceID, TaskID: snapshot.TaskID, Revision: snapshot.Revision, ExpectedSHA256: snapshot.SHA256, Name: "promoted-flow", Title: "Promoted flow"})
	if err != nil || promoted.Draft == nil || promoted.Draft.Revision != 1 {
		t.Fatalf("PromoteGenerated()=%#v,%v", promoted, err)
	}
	// 已晋升目标的旧 revision 再次写入必须冲突；来源审批仍保持原事实。
	if _, err = promoter.PromoteGenerated(t.Context(), PromoteRequest{WorkspaceID: workspaceID, TaskID: snapshot.TaskID, Revision: snapshot.Revision, ExpectedSHA256: snapshot.SHA256, Name: "promoted-flow", Title: "Conflict"}); !errors.Is(err, flowregistry.ErrRevisionConflict) {
		t.Fatalf("stale promotion=%v", err)
	}
	got, err := flows.Get(t.Context(), workspaceID, "promoted-flow")
	if err != nil || got.Draft.Revision != 1 || got.Draft.Spec.Title != "Promoted flow" {
		t.Fatalf("conflict changed draft: %#v,%v", got, err)
	}
}
