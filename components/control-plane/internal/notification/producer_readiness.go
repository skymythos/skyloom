package notification

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

var roleProducerTables = []string{"collaboration_roots", "collaboration_delegations", "collaboration_outbox"}

func installRoleProducers(ctx context.Context, tx pgx.Tx) error {
	definition, err := migrations.ReadFile("migrations/002_collaboration_notifications.sql")
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, string(definition)); err != nil {
		return err
	}
	for _, table := range roleProducerTables {
		var exists bool
		if err = tx.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, table).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			continue
		}
		identifier := pgx.Identifier{table}.Sanitize()
		query := fmt.Sprintf(`DROP TRIGGER IF EXISTS console_state_changed ON %s;
		CREATE TRIGGER console_state_changed BEFORE INSERT OR UPDATE OR DELETE ON %s
		FOR EACH ROW EXECUTE FUNCTION console_state_collaboration_changed()`, identifier, identifier)
		if _, err = tx.Exec(ctx, query); err != nil {
			return err
		}
	}
	return nil
}

// PG 覆盖与外部基线是两个独立门槛。缺任一 CP 源表/trigger 时，scope 的动态 mode 不能越权提升。
// 例如 roles 只有 roots/delegations 没 outbox → producer_ready=false，即使本地 baseline 成功也保持 legacy。
func updateProducerReadiness(ctx context.Context, tx pgx.Tx) error {
	groups := map[string][]string{
		"environment.personal": {"user_personal_development_environments"},
		"chat.conversations":   {"workspace_chat_conversations"},
		"chat.projects":        {}, "chat.threads": {}, "chat.roles": roleProducerTables,
		"serverless.functions": {"serverless_functions", "serverless_triggers"},
		"tasks.summary":        {"task_orchestration_records"},
	}
	for topic, tables := range groups {
		var ready bool
		if err := tx.QueryRow(ctx, `SELECT count(*)=cardinality($1::text[]) FROM unnest($1::text[]) AS required(name)
		WHERE EXISTS(SELECT 1 FROM pg_trigger t WHERE t.tgrelid=to_regclass(required.name)
		AND t.tgname='console_state_changed' AND NOT t.tgisinternal AND t.tgenabled<>'D')`, tables).Scan(&ready); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE console_state_topics SET producer_ready=$2 WHERE topic=$1`, topic, ready); err != nil {
			return err
		}
	}
	return nil
}
