package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type projectionSource struct {
	*threadToolRepository
	details, bindings int
}

func (s *projectionSource) GetConversation(context.Context, string, string, string) (workspaceagent.ConversationDetail, error) {
	s.details++
	return workspaceagent.ConversationDetail{}, errors.New("unexpected conversation history read")
}

func (s *projectionSource) GetConversationBinding(ctx context.Context, user, id string) (workspaceagent.Conversation, error) {
	s.bindings++
	return s.threadToolRepository.GetConversationBinding(ctx, user, id)
}

func TestProjectWorkbenchPollingReadsOnlyCommittedProjection(t *testing.T) {
	ctx := t.Context()
	r, pool, _, _ := newPostgresFixture(t, "workbench-read")
	f := newThreadToolFixture(t)
	source := &projectionSource{threadToolRepository: f.repo}
	service, err := workspaceagent.New(source)
	if err != nil {
		t.Fatal(err)
	}
	*f.app.TurnsPtrForTest() = service
	if err = f.app.SetProjectDispatch(r, dispatchPrincipals{f.principal}); err != nil {
		t.Fatal(err)
	}
	q := workspaceagent.ProjectWorkbenchRequest{WorkspaceID: f.repo.project.WorkspaceID, ProjectID: f.repo.project.ID, ParentConversationID: "main", ProjectionOnly: true}
	poll := func() api.ProjectWorkbenchEvents {
		t.Helper()
		index, bindings := len(f.repo.requests), source.bindings
		page, err := f.app.GetProjectWorkbenchEvents(ctx, f.principal, q)
		if err != nil || source.details != 0 || source.bindings != bindings+1 || len(f.repo.requests) != index+1 || f.repo.requests[index].Operation != "project.get" {
			t.Fatalf("poll touched history or refreshed Runner: bindings=%d details=%d requests=%v err=%v", source.bindings, source.details, f.repo.requests[index:], err)
		}
		return page
	}
	if page := poll(); !page.ResetRequired || page.Snapshot != nil || page.Scope.RuntimeGeneration != 7 {
		t.Fatalf("missing projection: %+v", page)
	}
	if err = f.app.ReconcileProjectWorkbenches(ctx); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("read registered observer: %v", err)
	}
	snapshot := api.ProjectThreadSnapshot{SchemaVersion: 1, WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, ParentConversationID: q.ParentConversationID, ObservedAt: time.Now().UTC(), Threads: []api.Thread{f.repo.thread}}
	f.repo.response["project.thread.snapshot"], _ = json.Marshal(snapshot)
	first, err := f.app.GetProjectWorkbench(ctx, f.principal, q)
	if err != nil {
		t.Fatal(err)
	}
	q.AfterCursor = first.Watermark
	version := func() string {
		t.Helper()
		var xmin string
		if err := pool.QueryRow(ctx, "SELECT xmin::text FROM workspace_agent_project_workbenches").Scan(&xmin); err != nil {
			t.Fatal(err)
		}
		return xmin
	}
	before := version()
	snapshot.Capacity.Busy = 3
	f.repo.response["project.thread.snapshot"], _ = json.Marshal(snapshot)
	if page := poll(); page.ResetRequired || page.Snapshot == nil || page.Snapshot.Capacity.Busy != 0 || version() != before {
		t.Fatalf("poll changed observed facts: %+v", page)
	}
	if err = f.app.ReconcileProjectWorkbenches(ctx); err != nil {
		t.Fatal(err)
	}
	if page := poll(); page.ResetRequired || page.Snapshot == nil || page.Snapshot.Capacity.Busy != 3 || page.NextCursor != first.Watermark || version() == before {
		t.Fatalf("background telemetry not visible: %+v", page)
	}
	f.repo.response["project.thread.snapshot"] = json.RawMessage(`{}`)
	if err = f.app.ReconcileProjectWorkbenches(ctx); !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
		t.Fatalf("missing failure: %v", err)
	}
	if page := poll(); page.Snapshot == nil || !page.Snapshot.Stale || page.ResetRequired {
		t.Fatalf("lost stale state: %+v", page)
	}
	f.repo.Mu.Lock()
	parent := f.repo.Conversations["main"]
	parent.EnvironmentGeneration++
	f.repo.Conversations["main"] = parent
	f.repo.Mu.Unlock()
	if page := poll(); !page.ResetRequired || page.Scope.RuntimeGeneration != 8 || page.Snapshot != nil || len(page.Events) != 0 || page.Watermark != 0 {
		t.Fatalf("returned history from previous generation: %+v", page)
	}
}

func TestProjectWorkbenchProjectionRevalidatesOwnerAndParent(t *testing.T) {
	r, _, _, _ := newPostgresFixture(t, "workbench-revoked")
	f := newThreadToolFixture(t)
	if err := f.app.SetProjectDispatch(r, dispatchPrincipals{f.principal}); err != nil {
		t.Fatal(err)
	}
	q := workspaceagent.ProjectWorkbenchRequest{WorkspaceID: f.repo.project.WorkspaceID, ProjectID: f.repo.project.ID, ParentConversationID: "main", ProjectionOnly: true}
	for _, field := range []string{"userId", "workspaceId", "id", "mainConversationId"} {
		result := map[string]string{"userId": f.principal.SubjectID, "workspaceId": q.WorkspaceID, "id": q.ProjectID, "mainConversationId": "main"}
		result[field] = "other"
		f.repo.response["project.get"], _ = json.Marshal(result)
		page, err := f.app.GetProjectWorkbenchEvents(t.Context(), f.principal, q)
		if !errors.Is(err, workspaceagent.ErrForbidden) || page.Snapshot != nil || page.Scope.Key != "" {
			t.Fatalf("foreign %s: %+v, %v", field, page, err)
		}
	}
	delete(f.repo.response, "project.get")
	f.repo.bindingFailure = workspaceagent.ErrNotFound
	if _, err := f.app.GetProjectWorkbenchEvents(t.Context(), f.principal, q); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("missing parent mistaken for missing projection: %v", err)
	}
}
