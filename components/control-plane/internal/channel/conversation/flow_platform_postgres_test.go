package conversation_test

import (
	"encoding/json"
	"fmt"
	"testing"

	agents "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/jackc/pgx/v5/pgxpool"
)

func insertPlatformCompletion(t *testing.T, pool *pgxpool.Pool, run automation.Run) {
	t.Helper()
	body, err := json.Marshal(run)
	if err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(t.Context(), `INSERT INTO cowork_dag_runs(workspace_id,id,created_by,idempotency_key,request_digest,status,body) VALUES($1,$2,$3,'key','digest',$4,$5) ON CONFLICT(workspace_id,id) DO UPDATE SET body=EXCLUDED.body,status=EXCLUDED.status`, run.WorkspaceID, run.ID, run.CreatedBy, run.Status, body)
	if err != nil {
		t.Fatal(err)
	}
	event := automation.Event{ID: fmt.Sprintf("private-g%d", run.ExecutionGeneration), WorkspaceID: run.WorkspaceID, Source: "cowork", Type: "cowork.run.succeeded", Data: map[string]any{"runId": run.ID, "status": "succeeded", "executionGeneration": run.ExecutionGeneration, "deliverTo": run.DeliverTo}}
	body, err = json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(t.Context(), `INSERT INTO cowork_events(workspace_id,source,id,digest,body) VALUES($1,'cowork',$2,'digest',$3)`, run.WorkspaceID, event.ID, body)
	if err != nil {
		t.Fatal(err)
	}
}

func TestPostgresPlatformCompletionKeepsExecutionGeneration(t *testing.T) {
	repository, _, pool, workspace, user := newPostgresLarkFixture(t)
	if err := (agents.PostgresStore{Pool: pool}).Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	run := automation.Run{ID: "private-run", WorkspaceID: workspace, CreatedBy: user, RunAs: user, Status: "succeeded", ExecutionGeneration: 1, DeliverTo: &automation.DeliverTarget{PlatformBotID: "platform-bot-current", ExternalUserID: "ou_me"}}
	insertPlatformCompletion(t, pool, run)
	values, err := repository.ListFlowCompletions(t.Context(), 20)
	if err != nil || len(values) != 1 || values[0].ExternalUserID != "ou_me" || values[0].PlatformBotID != "platform-bot-current" {
		t.Fatal(values, err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO lark_channel_outbox(id,dedupe_key,kind,payload,state,attempts,available_at,created_at,updated_at) VALUES('private','flow-completed:lark:tenant:private-run:g1','flow.completed',$1,'delivered',0,now(),now(),now())`, `{"workspaceId":"`+workspace+`","runId":"private-run","platformBotId":"platform-bot-current","executionGeneration":1}`); err != nil {
		t.Fatal(err)
	}
	values, err = repository.ListFlowCompletions(t.Context(), 20)
	if err != nil || len(values) != 0 {
		t.Fatal("delivered result was selected", values, err)
	}
	run.ExecutionGeneration = 2
	insertPlatformCompletion(t, pool, run)
	values, err = repository.ListFlowCompletions(t.Context(), 20)
	if err != nil || len(values) != 1 || values[0].ExecutionGeneration != 2 {
		t.Fatal("recovery was suppressed or stale result selected", values, err)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE cowork_dag_runs SET status='running' WHERE workspace_id=$1 AND id=$2`, workspace, run.ID); err != nil {
		t.Fatal(err)
	}
	values, err = repository.ListFlowCompletions(t.Context(), 20)
	if err != nil || len(values) != 0 {
		t.Fatal("active run delivered old result", values, err)
	}
}
