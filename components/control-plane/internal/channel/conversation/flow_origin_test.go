package conversation_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	agents "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	conversation "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"testing"
)

func TestOriginCompletionDoesNotRequireGroupBindingAndPreservesGeneration(t *testing.T) {
	repository, _, pool, workspace, _ := newPostgresLarkFixture(t)
	application, err := conversation.NewApplication(repository, testResolver{principals: map[string]conversation.Principal{}}, &testSubmitter{turns: map[string]string{}})
	if err != nil {
		t.Fatal(err)
	}
	if err := (agents.PostgresStore{Pool: pool}).Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	application.SetFlowOriginAuthorizer(func(context.Context, conversation.OutboxPayload) error { return nil })
	origin := &automation.MessageOrigin{Provider: "lark", TenantID: "tenant", ConnectionID: "connection", ChatID: "unbound-chat", RootMessageID: "root", MessageID: "trigger"}
	completion := conversation.FlowCompletion{Origin: origin, ExecutionGeneration: 1, Locator: conversation.ChatLocator{Provider: "lark", TenantID: "tenant", ExternalChatID: origin.ChatID}, RunID: "origin-run-" + workspace, WorkspaceID: workspace, FlowName: "repair", Status: "succeeded", Conclusion: "done"}
	relay, err := conversation.NewFlowCompletionRelay(repository, application, "https://console.example")
	if err != nil {
		t.Fatal(err)
	}
	first, err := relay.Relay(t.Context(), completion)
	if err != nil {
		t.Fatal(err)
	}
	again, err := relay.Relay(t.Context(), completion)
	if err != nil || again.ID != first.ID {
		t.Fatal("duplicate delivery", again, err)
	}
	completion.ExecutionGeneration = 2
	second, err := relay.Relay(t.Context(), completion)
	if err != nil || second.ID == first.ID {
		t.Fatal("generation reused", err)
	}
	row, err := repository.FlowCompletionOutboxAtGeneration(t.Context(), workspace, completion.RunID, 2)
	if err != nil || row.ID != second.ID {
		t.Fatal(row, err)
	}
	var payload conversation.OutboxPayload
	if err = json.Unmarshal(row.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.ExternalThreadID != "root" || payload.OriginMessageID != "trigger" || payload.ConnectionID != "connection" {
		t.Fatal(payload)
	}
	application.SetFlowOriginAuthorizer(func(context.Context, conversation.OutboxPayload) error { return conversation.ErrForbidden })
	if err = application.AuthorizeDelivery(t.Context(), row); !errors.Is(err, conversation.ErrForbidden) {
		t.Fatal("revoked source delivered", err)
	}
}

func TestOriginCompletionQueryUsesCurrentTerminalGeneration(t *testing.T) {
	repository, _, pool, workspace, _ := newPostgresLarkFixture(t)
	store := agents.PostgresStore{Pool: pool}
	if err := store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	origin := &automation.MessageOrigin{Provider: "lark", TenantID: "tenant", ConnectionID: "connection", ChatID: "unbound-chat", RootMessageID: "root", MessageID: "trigger"}
	run := automation.Run{WorkspaceID: workspace, ID: "source-query", Status: "succeeded", CreatedBy: "user", ExecutionGeneration: 2, Origin: origin}
	raw, err := json.Marshal(run)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), `INSERT INTO cowork_dag_runs(workspace_id,id,created_by,idempotency_key,request_digest,status,body)VALUES($1,$2,'user','key','digest',$3,$4)`, workspace, run.ID, run.Status, raw); err != nil {
		t.Fatal(err)
	}
	for _, g := range []uint64{1, 2} {
		event := automation.Event{ID: fmt.Sprintf("source-query-g%d", g), WorkspaceID: workspace, Source: "cowork", Type: "cowork.run.succeeded", Data: map[string]any{"runId": run.ID, "status": "succeeded", "executionGeneration": g, "origin": origin}}
		raw, err = json.Marshal(event)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = pool.Exec(t.Context(), `INSERT INTO cowork_events(workspace_id,source,id,digest,body)VALUES($1,'cowork',$2,'digest',$3)`, workspace, event.ID, raw); err != nil {
			t.Fatal(err)
		}
	}
	found, err := repository.ListFlowCompletions(t.Context(), 50)
	if err != nil || len(found) != 1 || found[0].ExecutionGeneration != 2 || found[0].Origin.ChatID != "unbound-chat" {
		t.Fatal(found, err)
	}
	if _, err = pool.Exec(t.Context(), `UPDATE cowork_dag_runs SET status='running' WHERE workspace_id=$1 AND id=$2`, workspace, run.ID); err != nil {
		t.Fatal(err)
	}
	found, err = repository.ListFlowCompletions(t.Context(), 50)
	if err != nil || len(found) != 0 {
		t.Fatal("active generation delivered stale completion", found, err)
	}
}
