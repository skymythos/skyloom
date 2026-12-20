package workflow

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	flowdesign "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/authoring"
	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	planningstore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/store"
)

// 快照由规划仓库拥有，审批与晋升仍沿用既有 HTTP 路径、身份与错误码。
func TestGeneratedFlowRoutesSeparatePlanningAndAssetAuthorities(t *testing.T) {
	planner, err := flowplanner.New(flowplanner.Config{Agent: flowplanner.AgentFunc(func(context.Context, flowplanner.AgentRequest) (flowplanner.Proposal, error) {
		return flowplanner.Proposal{Source: flowplanner.Source{Kind: flowplanner.SourceGenerated}, Explanation: "repair retry", Confidence: 0.5, Risk: flowplanner.RiskHigh, WorkNodes: []flowspec.WorkNode{{ID: "repair", Title: "Repair", Kind: flowspec.WorkNodeGenerated, Prompt: "Repair and test retry", Model: "coding", Outputs: []string{"patch"}}}}, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := planner.Plan(t.Context(), flowplanner.Request{WorkspaceID: "workspace-a", TaskID: "task-a", Revision: 1, Intent: "repair retry", Policy: flowplanner.CapabilityPolicy{Models: []string{"coding"}}})
	if err != nil {
		t.Fatal(err)
	}
	snapshots := planningstore.NewMemory()
	if _, err = snapshots.SaveGenerated(t.Context(), snapshot); err != nil {
		t.Fatal(err)
	}
	flows := flowregistry.NewMemory()
	handler := New(Services{Flows: flows, Generated: snapshots, Promotion: flowdesign.NewPromotion(flows, snapshots)})
	call := func(method, path string, body any, admin bool) *httptest.ResponseRecorder {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		if body == nil {
			raw = nil
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, authorizedRequest(t, method, path, raw, "workspace-a", admin))
		return recorder
	}
	get := call(http.MethodGet, "/api/v1/flow/generated-get?workspaceId=workspace-a&taskId=task-a&revision=1", nil, false)
	assertCode(t, get, http.StatusOK, "ok")
	promotion := flowdesign.PromoteRequest{WorkspaceID: "workspace-a", TaskID: "task-a", Revision: 1, ExpectedSHA256: snapshot.SHA256, Name: "reusable-repair", Title: "Repair"}
	assertCode(t, call(http.MethodPost, "/api/v1/flow/generated-promote", promotion, true), http.StatusConflict, "workflow.flow.approval_required")
	approval := map[string]any{"workspaceId": "workspace-a", "taskId": "task-a", "revision": 1, "expectedSha256": snapshot.SHA256}
	assertCode(t, call(http.MethodPost, "/api/v1/flow/generated-approve", approval, false), http.StatusForbidden, "auth.forbidden")
	assertCode(t, call(http.MethodPost, "/api/v1/flow/generated-approve", approval, true), http.StatusOK, "ok")
	approved, err := snapshots.GetGenerated(t.Context(), "workspace-a", "task-a", 1)
	if err != nil || approved.ApprovedBy != "user-a" {
		t.Fatalf("approval identity=%#v,%v", approved, err)
	}
	assertCode(t, call(http.MethodPost, "/api/v1/flow/generated-promote", promotion, true), http.StatusCreated, "ok")
	if value, err := flows.Get(t.Context(), "workspace-a", "reusable-repair"); err != nil || value.Draft == nil || value.Draft.Spec.WorkNodes[0].Prompt != "Repair and test retry" {
		t.Fatalf("approved direct snapshot promotion failed: %+v, %v", value, err)
	}
	assertCode(t, call(http.MethodGet, fmt.Sprintf("/api/v1/flow/generated-get?workspaceId=workspace-a&taskId=task-a&revision=%d", 2), nil, false), http.StatusNotFound, "workflow.flow.not_found")
}
