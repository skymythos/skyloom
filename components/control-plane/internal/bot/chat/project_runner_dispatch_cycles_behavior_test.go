package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type runnerCycleRepository struct {
	*chattest.MemoryProjectDispatchRepository
	workspaceagent.ProjectWorkbenchRepository

	events  []workspaceagent.WorkbenchCycleEvent
	failure error
}

func (r runnerCycleRepository) WorkbenchCycleEvents(context.Context, workspaceagent.WorkbenchTarget) ([]workspaceagent.WorkbenchCycleEvent, error) {
	return r.events, r.failure
}

// 投影与 Runner 可能同时包含同一派发事件；缺失保留历史则必须标明未知，不能伪造零等待。
func TestRunnerDispatchCycleProjectionDeduplicatesAndRetainsUnknownHistory(t *testing.T) {
	for _, mode := range []string{"duplicate-projection", "retention-reset", "foreign-authority", "missing-principal", "projection-failure", "bad-snapshot", "bad-event-page"} {
		t.Run(mode, func(t *testing.T) {
			f, repo, q := newDispatchFixture(t)
			owner, err := repo.ClaimRunnerDispatchAuthority(t.Context(), workspaceagent.RunnerScope(f.principal, q.WorkspaceID, q.ProjectID, q.ParentConversationID))
			if err != nil || owner == nil {
				t.Fatalf("owner: %+v %v", owner, err)
			}
			target := testWorkbenchTarget(q.WorkspaceID, f.principal.SubjectID)
			target.OrganizationID = owner.OrganizationID
			target.Scope.ProjectID, target.Scope.ParentConversationID = q.ProjectID, q.ParentConversationID
			base := time.Date(2026, 11, 13, 0, 0, 0, 0, time.UTC)
			snapshot := api.ProjectThreadSnapshot{SchemaVersion: 1, WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, ParentConversationID: q.ParentConversationID, DispatchAuthority: owner, Watermark: 5}
			page := api.ProjectSourceEvents{SchemaVersion: 1, NextCursor: 5}
			projected := []workspaceagent.WorkbenchCycleEvent{}
			for index, id := range []string{"a", "b"} {
				accepted := base.Add(time.Duration(index+1) * time.Second)
				snapshot.Dispatches = append(snapshot.Dispatches, api.ProjectDispatchCycleRecord{OperationID: id, WorkItemID: id, OperationRevision: 1, Revision: 2, Phase: "accepted", CreatedAt: base, UpdatedAt: accepted, AcceptedAt: accepted})
				for revision, phase := range []string{"pending_capacity", "accepted"} {
					at := base
					if revision == 1 {
						at = accepted
					}
					event := api.ProjectSourceEvent{SchemaVersion: 1, WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, ParentConversationID: q.ParentConversationID, Sequence: uint64(len(page.Events) + 1), DispatchID: id, DispatchRevision: uint64(revision + 1), Type: "dispatch." + phase, OccurredAt: at}
					page.Events = append(page.Events, event)
					projected = append(projected, workspaceagent.WorkbenchCycleEvent{OperationID: id, Revision: uint64(revision + 1), Source: event})
				}
			}
			// 分页 RPC 比快照稍新时，不能把快照水位后的事件混入本次统计。
			page.Events = append(page.Events, api.ProjectSourceEvent{Sequence: 6, DispatchID: "future", DispatchRevision: 1, Type: "dispatch.pending_capacity", OccurredAt: base})
			if mode == "retention-reset" {
				projected, page.Events, page.ResetRequired = nil, nil, true
			}
			if mode == "foreign-authority" {
				foreign := *owner
				foreign.Epoch++
				snapshot.DispatchAuthority = &foreign
			}
			if mode == "missing-principal" {
				(*f.app.DispatchPrincipalsPtrForTest()) = nil
			}
			projection := runnerCycleRepository{MemoryProjectDispatchRepository: repo, events: projected}
			if mode == "projection-failure" {
				projection.failure = workspaceagent.ErrAgentServerUnavailable
			}
			(*f.app.DispatchesPtrForTest()) = projection
			f.repo.response["project.thread.snapshot"] = workspaceagent.DispatchPayloadForTest(snapshot)
			f.repo.response["project.thread.events"] = workspaceagent.DispatchPayloadForTest(page)
			if mode == "bad-snapshot" {
				f.repo.response["project.thread.snapshot"] = json.RawMessage(`{`)
			}
			if mode == "bad-event-page" {
				f.repo.response["project.thread.events"] = json.RawMessage(`{`)
			}
			analytics := api.ProjectAnalytics{ObservedAt: base.Add(10 * time.Second)}
			err = f.app.MergeWorkbenchDispatchCyclesForTest(t.Context(), target, &analytics)
			switch mode {
			case "projection-failure", "bad-snapshot", "bad-event-page":
				if !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
					t.Fatalf("unavailable facts became complete statistics: %+v %v", analytics.Cycle, err)
				}
			case "foreign-authority":
				if !errors.Is(err, workspaceagent.ErrForbidden) {
					t.Fatalf("foreign snapshot accepted: %v", err)
				}
			case "missing-principal":
				if !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
					t.Fatalf("missing principal accepted: %v", err)
				}
			case "retention-reset":
				if err != nil || analytics.Cycle.Queued.UnknownIntervals != 2 || analytics.Cycle.Queued.Status != "partial" {
					t.Fatalf("missing Runner history invented zero waiting: %+v %v", analytics.Cycle.Queued, err)
				}
			default:
				if err != nil || analytics.Cycle.Queued.Milliseconds != 3000 || len(analytics.Cycle.Queued.OpenSince) != 0 || analytics.Cycle.Queued.UnknownIntervals != 0 {
					t.Fatalf("duplicate or future event changed queue time: %+v %v", analytics.Cycle.Queued, err)
				}
			}
		})
	}
}
