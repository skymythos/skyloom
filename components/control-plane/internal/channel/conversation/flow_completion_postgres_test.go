package conversation_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	conversation "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
)

// 群绑定只作为编排结果的去向：编排结果只由群绑定和允许列表授权。
func TestPostgresListFlowCompletionsFollowsTheGroupBinding(t *testing.T) {
	repository, _, pool, workspaceID, _ := newPostgresLarkFixture(t)
	if err := (agentsservice.PostgresStore{Pool: pool}).Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	chatID, runID := "oc-flow-"+workspaceID, "run-flow-"+workspaceID
	binding := conversation.ChatBinding{Provider: "lark", TenantID: "tenant-it", ExternalChatID: chatID, ChatType: conversation.ChatTypeGroup, WorkspaceID: workspaceID, Enabled: true, Revision: 1, CreatedAt: now, UpdatedAt: now}
	if err := repository.PutChatBinding(t.Context(), binding, 0); err != nil {
		t.Fatal(err)
	}
	if saved, err := repository.GetChatBinding(t.Context(), binding.Provider, binding.TenantID, chatID); err != nil || !saved.IsGroup() || saved.UserID != "" || saved.AgentBotID != "" {
		t.Fatalf("saved=%#v err=%v", saved, err)
	}
	insert := func(t *testing.T, eventID, workspace, eventType, data string) {
		t.Helper()
		body := fmt.Sprintf(`{"id":"%s","workspaceId":"%s","source":"cowork","type":"%s","subject":"flow-1","data":%s}`, eventID, workspace, eventType, data)
		if _, err := pool.Exec(t.Context(), `INSERT INTO cowork_events(workspace_id,source,id,digest,body) VALUES($1,'cowork',$2,'digest',$3)`, workspace, eventID, body); err != nil {
			t.Fatal(err)
		}
	}
	delivered := fmt.Sprintf(`{"runId":"%s","status":"succeeded","definitionName":"日报","conclusion":"已生成","deliverTo":{"externalChatId":"%s"}}`, runID, chatID)
	// 同一个 Run 的两条事件只入队一次。
	insert(t, runID+":succeeded", workspaceID, "cowork.run.succeeded", delivered)
	insert(t, runID+":replay", workspaceID, "cowork.run.succeeded", delivered)
	// 没有 deliverTo 的事件和非终态事件不投影。
	insert(t, runID+"-plain", workspaceID, "cowork.run.succeeded", fmt.Sprintf(`{"runId":"%s-plain","status":"succeeded"}`, runID))
	insert(t, runID+":created", workspaceID, "cowork.run.created", delivered)
	// 其他工作区的事件即使指向同一个群也不投影。
	foreignWorkspace := workspaceID + "-other"
	insert(t, runID+"-foreign", foreignWorkspace, "cowork.run.failed", fmt.Sprintf(`{"runId":"%s-foreign","status":"failed","deliverTo":{"externalChatId":"%s"}}`, runID, chatID))
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM cowork_events WHERE workspace_id IN ($1,$2)", workspaceID, foreignWorkspace)
		_, _ = pool.Exec(context.Background(), "DELETE FROM lark_channel_outbox WHERE dedupe_key LIKE 'flow-completed:%'||$1||'%'", workspaceID)
	})
	found := func(t *testing.T) []conversation.FlowCompletion {
		t.Helper()
		completions, err := repository.ListFlowCompletions(t.Context(), 50)
		if err != nil {
			t.Fatal(err)
		}
		mine := []conversation.FlowCompletion{}
		for _, value := range completions {
			if value.Locator.ExternalChatID == chatID {
				mine = append(mine, value)
			}
		}
		return mine
	}
	mine := found(t)
	if len(mine) != 2 {
		t.Fatalf("only the delivered events of this workspace are candidates: %#v", mine)
	}
	completion := mine[0]
	if completion.RunID != runID || completion.Locator.Provider != "lark" || completion.Locator.TenantID != "tenant-it" || completion.WorkspaceID != workspaceID || completion.Conclusion != "已生成" {
		t.Fatalf("completion=%#v", completion)
	}
	application, err := conversation.NewApplication(repository, testResolver{principals: map[string]conversation.Principal{}}, &testSubmitter{turns: map[string]string{}})
	if err != nil {
		t.Fatal(err)
	}
	relay, err := conversation.NewFlowCompletionRelay(repository, application, "https://console.example.com")
	if err != nil {
		t.Fatal(err)
	}
	application.SetChatAllowlist(&testAllowlist{allowed: map[string]bool{workspaceID + "\x00" + chatID: true}})
	for _, value := range mine {
		outbox, relayErr := relay.Relay(t.Context(), value)
		if relayErr != nil {
			t.Fatal(relayErr)
		}
		if relayErr = application.AuthorizeDelivery(t.Context(), outbox); relayErr != nil {
			t.Fatalf("an enabled group binding must receive the post: %v", relayErr)
		}
	}
	var rows int
	if err = pool.QueryRow(t.Context(), `SELECT count(*) FROM lark_channel_outbox WHERE kind=$1 AND dedupe_key=$2`, conversation.OutboxKindFlowCompleted, "flow-completed:lark:tenant-it:"+runID).Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("one Run keeps one outbox row: rows=%d err=%v", rows, err)
	}
	if mine = found(t); len(mine) != 0 {
		t.Fatalf("a posted Run must not be projected again: %#v", mine)
	}
	if _, err = pool.Exec(t.Context(), `DELETE FROM lark_channel_outbox WHERE dedupe_key=$1`, "flow-completed:lark:tenant-it:"+runID); err != nil {
		t.Fatal(err)
	}
	disabled := binding
	disabled.Enabled, disabled.Revision = false, 2
	if err = repository.PutChatBinding(t.Context(), disabled, 1); err != nil {
		t.Fatal(err)
	}
	if mine = found(t); len(mine) != 0 {
		t.Fatalf("a disabled group binding must not receive posts: %#v", mine)
	}
	if _, err = repository.ListFlowCompletions(t.Context(), 0); err == nil {
		t.Fatal("a non-positive limit must be refused")
	}
}

func TestPostgresListFlowCompletionsIsIdleWithoutCoworkEvents(t *testing.T) {
	repository, _, pool, _, _ := newPostgresLarkFixture(t)
	var present bool
	if err := pool.QueryRow(t.Context(), `SELECT to_regclass('cowork_events') IS NOT NULL`).Scan(&present); err != nil {
		t.Fatal(err)
	}
	if present {
		t.Skip("cowork_events already exists in this database")
	}
	completions, err := repository.ListFlowCompletions(t.Context(), 10)
	if err != nil || len(completions) != 0 {
		t.Fatalf("completions=%#v err=%v", completions, err)
	}
}
