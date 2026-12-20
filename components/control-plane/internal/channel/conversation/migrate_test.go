package conversation_test

import (
	"errors"
	"testing"

	conversation "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	"github.com/jackc/pgx/v5/pgxpool"
)

// 迁移的每一步失败时都返回错误，不继续执行后面的步骤。
func TestMigrateReportsAnUnreachableDatabase(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), "postgres://fusion@127.0.0.1:1/fusion?connect_timeout=1")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	repository, err := conversation.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(t.Context()); err == nil {
		t.Fatal("a migration against an unreachable database succeeded")
	}
}

// 迁移 003 删除助手私聊绑定和 agent_cowork_id 列，保留个人私聊绑定和群绑定。
// 重复执行迁移不报错，也不改变结果。
func TestPostgresMigrationRetiresAssistantBindings(t *testing.T) {
	repository, _, pool, workspaceID, userID := newPostgresLarkFixture(t)
	ctx := t.Context()
	if _, err := pool.Exec(ctx, `ALTER TABLE lark_channel_chat_bindings ADD COLUMN agent_cowork_id text NULL`); err != nil {
		t.Fatal(err)
	}
	rows := []struct{ chatID, chatType, user, agentBot, cowork string }{
		{"oc-assistant-" + workspaceID, "direct", "", "", "acw-legacy"},
		{"oc-personal-" + workspaceID, "direct", userID, "agent-bot-a", ""},
		{"oc-group-" + workspaceID, "group", "", "", "acw-legacy"},
	}
	for _, row := range rows {
		if _, err := pool.Exec(ctx, `INSERT INTO lark_channel_chat_bindings(provider,tenant_id,external_chat_id,chat_type,user_id,workspace_id,agent_bot_id,agent_cowork_id,enabled,revision,updated_by,created_at,updated_at) VALUES('lark','tenant-it',$1,$2,$3,$4,$5,NULLIF($6,''),true,1,'',now(),now())`, row.chatID, row.chatType, row.user, workspaceID, row.agentBot, row.cowork); err != nil {
			t.Fatal(err)
		}
	}
	for attempt := range 2 {
		if err := repository.Migrate(ctx); err != nil {
			t.Fatalf("migration %d: %v", attempt, err)
		}
	}
	var columns int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_name='lark_channel_chat_bindings' AND column_name='agent_cowork_id'`).Scan(&columns); err != nil || columns != 0 {
		t.Fatalf("agent_cowork_id columns=%d err=%v", columns, err)
	}
	if _, err := repository.GetChatBinding(ctx, "lark", "tenant-it", rows[0].chatID); !errors.Is(err, conversation.ErrNotFound) {
		t.Fatalf("assistant direct binding survived: %v", err)
	}
	personal, err := repository.GetChatBinding(ctx, "lark", "tenant-it", rows[1].chatID)
	if err != nil || personal.ChatType != conversation.ChatTypeDirect || personal.UserID != userID || personal.AgentBotID != "agent-bot-a" {
		t.Fatalf("personal binding=%#v err=%v", personal, err)
	}
	group, err := repository.GetChatBinding(ctx, "lark", "tenant-it", rows[2].chatID)
	if err != nil || !group.IsGroup() || group.WorkspaceID != workspaceID || !group.Enabled {
		t.Fatalf("group binding=%#v err=%v", group, err)
	}
}
