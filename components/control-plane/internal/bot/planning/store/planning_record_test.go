package planningstore

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	workflowschema "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/schema/workflow"

	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresGeneratedSnapshotPlanningRecordRoundTrip(t *testing.T) {
	dsn := pgtest.Isolated(t)
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repository, err := NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := workflowschema.Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	workspaceID := fmt.Sprintf("planning-record-pg-%x", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM workflow_generated_flow_snapshots WHERE workspace_id=$1`, workspaceID)
	})
	base := generatedSnapshotWithPlanning(t)
	service, err := flowplanner.New(flowplanner.Config{Agent: proposalAgent{proposal: flowplanner.Proposal{Source: base.Source, Explanation: base.Explanation, Confidence: base.Confidence, Risk: base.Risk, WorkNodes: base.WorkNodes, Planning: base.Planning}}})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := service.Plan(t.Context(), flowplanner.Request{TaskID: "task-planning-roundtrip", WorkspaceID: workspaceID, Intent: "repair retries", Revision: 1, Policy: flowplanner.CapabilityPolicy{Models: []string{"coding"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repository.SaveGenerated(t.Context(), snapshot); err != nil {
		t.Fatal(err)
	}
	got, err := repository.GetGenerated(t.Context(), workspaceID, snapshot.TaskID, snapshot.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Snapshot.Planning, snapshot.Planning) || got.Snapshot.SHA256 != snapshot.SHA256 || flowplanner.VerifySnapshotDigest(got.Snapshot) != nil {
		t.Fatalf("planning snapshot did not survive PostgreSQL roundtrip: %#v", got.Snapshot)
	}
}

func TestMemoryGeneratedSnapshotPlanningRecordIsOwnershipIsolated(t *testing.T) {
	registry := NewMemory()
	snapshot := generatedSnapshotWithPlanning(t)
	saved, err := registry.SaveGenerated(t.Context(), snapshot)
	if err != nil {
		t.Fatal(err)
	}
	snapshot.Planning.Analysis.Constraints[0] = "caller mutation"
	saved.Snapshot.Planning.Analysis.Deliverables[0] = "returned mutation"
	saved.Snapshot.Planning.Decision.Assessments[0].Reason = "returned mutation"
	saved.Snapshot.Planning.Decision.Selected.Name = "returned mutation"

	got, err := registry.GetGenerated(t.Context(), snapshot.WorkspaceID, snapshot.TaskID, snapshot.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if got.Snapshot.Planning.Analysis.Constraints[0] != "preserve idempotency" || got.Snapshot.Planning.Analysis.Deliverables[0] != "patch" || got.Snapshot.Planning.Decision.Assessments[0].Reason != "covers retries" || got.Snapshot.Planning.Decision.Selected.Name != "payment-retry" {
		t.Fatalf("stored planning record was mutated: %#v", got.Snapshot.Planning)
	}
	got.Snapshot.Planning.Analysis.AcceptanceCriteria[0] = "get mutation"
	gotAgain, err := registry.GetGenerated(t.Context(), snapshot.WorkspaceID, snapshot.TaskID, snapshot.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if gotAgain.Snapshot.Planning.Analysis.AcceptanceCriteria[0] != "retries succeed" {
		t.Fatalf("GetGenerated returned shared planning memory: %#v", gotAgain.Snapshot.Planning)
	}
}

func generatedSnapshotWithPlanning(t *testing.T) flowplanner.Snapshot {
	t.Helper()
	selected := flowplanner.PlanningAssetReference{Kind: flowplanner.PlanningAssetFlow, Name: "payment-retry", Version: "1.2.3", Digest: strings.Repeat("c", 64)}
	planning := &flowplanner.PlanningRecord{
		Analysis: flowplanner.TaskAnalysis{Objective: "repair payment retries", Constraints: []string{"preserve idempotency"}, Deliverables: []string{"patch"}, AcceptanceCriteria: []string{"retries succeed"}, SearchQuery: "payment retry"},
		Decision: flowplanner.FlowDecision{Mode: "reuse", Selected: &selected, Assessments: []flowplanner.FlowAssessment{{Reference: selected, Suitable: true, Reason: "covers retries"}}, Reason: "exact published match", Confidence: 0.92, Risk: flowplanner.RiskLow},
	}
	service, err := flowplanner.New(flowplanner.Config{Agent: proposalAgent{proposal: flowplanner.Proposal{Source: flowplanner.Source{Kind: flowplanner.SourceGenerated}, Explanation: "generated for the task", Confidence: 0.9, Risk: flowplanner.RiskLow, WorkNodes: generatedSnapshot(t, false).WorkNodes, Planning: planning}}})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := service.Plan(t.Context(), flowplanner.Request{TaskID: "task-123", WorkspaceID: "payments", Intent: "repair retries", Revision: 1, Policy: flowplanner.CapabilityPolicy{Models: []string{"coding"}}})
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}
