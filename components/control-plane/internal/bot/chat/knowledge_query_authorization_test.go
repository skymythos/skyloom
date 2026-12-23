package workspaceagent_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func scopedKnowledgeQueries(t *testing.T, f *discoveryFixture, executor workspaceagent.QueryToolExecutor) []workspaceagent.AuthorizedQueryTool {
	t.Helper()
	registry, err := workspaceagent.NewQueryToolRegistry(workspaceagent.QueryToolRegistration{Definition: workspaceagent.QueryToolDefinition{
		Name: "knowledge_recall", Version: "v1", Description: "Read knowledge", Timeout: time.Second, MaxOutputBytes: 1024,
		InputSchema: json.RawMessage(`{"type":"object"}`), OutputSchema: json.RawMessage(`{"type":"object"}`),
	}, Executor: executor})
	if err != nil {
		t.Fatal(err)
	}
	f.worker.ConfigPtrForTest().QueryTools = registry
	f.worker.ConfigPtrForTest().ToolAuthorizer = &fixedQueryAuthorizer{refs: []workspaceagent.QueryToolRef{{Name: "knowledge_recall", Version: "v1"}}}
	queries, err := f.worker.ResolveWorkerQueriesForTest(iam.WithPrincipal(t.Context(), f.principal), f.lease.Turn, workspaceagent.ConversationTypeAssistantChat)
	if err != nil {
		t.Fatal(err)
	}
	return queries
}

func TestKnowledgeQueriesRejectRevokedMemberAndCanceledTurn(t *testing.T) {
	f := newDiscoveryFixture(t)
	executor := &recordingQueryExecutor{}
	queries := scopedKnowledgeQueries(t, f, executor)
	call := workspaceagent.QueryToolCall{Name: "knowledge_recall", Version: "v1", TurnID: f.lease.Turn.ID, WorkspaceID: "workspace-a", Arguments: json.RawMessage(`{"workspaceId":"workspace-a"}`)}
	ctx := iam.WithPrincipal(t.Context(), f.principal)
	if _, err := queries[0].ExecuteQuery(ctx, call); err != nil || len(executor.calls) != 1 {
		t.Fatalf("active query rejected: %v", err)
	}
	f.principals.principal.WorkspaceIDs = nil
	if _, err := queries[0].ExecuteQuery(ctx, call); err == nil || len(executor.calls) != 1 {
		t.Fatal("cached query read after membership revocation")
	}
	f.principals.principal = f.principal
	if _, _, err := f.repo.Cancel(t.Context(), "user-a", "workspace-a", f.lease.Turn.ConversationID, f.lease.Turn.ID, f.lease.Turn.Revision, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := queries[0].ExecuteQuery(ctx, call); err == nil || len(executor.calls) != 1 {
		t.Fatal("cached query read after Turn cancellation")
	}
}

func TestKnowledgeQueryDoesNotPublishResultAfterMidQueryRevocation(t *testing.T) {
	f := newDiscoveryFixture(t)
	executed := false
	queries := scopedKnowledgeQueries(t, f, workspaceagent.QueryToolExecutorFunc(func(context.Context, workspaceagent.QueryToolCall) (json.RawMessage, error) {
		executed = true
		f.principals.principal.WorkspaceIDs = nil
		return json.RawMessage(`{"hits":[{"content":"private knowledge"}]}`), nil
	}))
	output, err := queries[0].ExecuteQuery(iam.WithPrincipal(t.Context(), f.principal), workspaceagent.QueryToolCall{
		Name: "knowledge_recall", Version: "v1", TurnID: f.lease.Turn.ID, WorkspaceID: "workspace-a", Arguments: json.RawMessage(`{"workspaceId":"workspace-a"}`),
	})
	if !executed || err == nil || len(output) != 0 {
		t.Fatalf("revoked member received query output: %s, %v", output, err)
	}
}
