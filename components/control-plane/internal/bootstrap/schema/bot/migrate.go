package botschema

import (
	"context"
	"embed"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*/*.sql
var migrations embed.FS

var legacyMigrations = []string{
	"migrations/identity/001_agent_cowork.sql",
	"migrations/identity/002_agent_cowork_runtime.sql",
	"migrations/identity/003_agent_cowork_flows.sql",
	"migrations/identity/004_agent_cowork_pi_runtime.sql",
	"migrations/identity/005_agent_cowork_governance.sql",
	"migrations/governance/001_agent_cowork_chat_allowlist.sql",
	"migrations/memory/001_agent_cowork_memories.sql",
	"migrations/routine/001_agent_cowork_routines.sql",
}

// retirements are the schema versions after the version 1 rename. Each one
// retires the tables of one removed assistant feature. A version runs once; the
// statements are also safe to repeat, so a crash between the statements and the
// ledger row only repeats them.
var retirements = []struct {
	version    int
	statements []string
}{
	// 助手例行任务已退役；定时编排不使用这张表。
	{2, []string{`DROP TABLE IF EXISTS agent_routines`}},
	// Agent Cowork 助手已退役，Fusion Bot 取代了它。先停用助手的服务用户，让它们不能再以
	// 任何身份运行；保留用户行，因为历史的会话、运行和观测记录引用它们。然后删除记忆和助手表。
	// 会话允许列表 bot_chat_allowlist 和 bot_workspace_policies 保留。
	{3, []string{
		`DO $$ BEGIN
  IF to_regclass('bot_identities') IS NOT NULL THEN
    UPDATE users SET status='deactivated', revision=revision+1, updated_at=now()
    WHERE kind='service' AND status<>'deactivated' AND id IN (SELECT service_user_id FROM bot_identities);
  END IF;
END $$`,
		`DROP TABLE IF EXISTS bot_memories`,
		`DROP TABLE IF EXISTS bot_identities`,
	}},
}

// Migrate upgrades the legacy assistant stores in one transaction. A
// transaction-scoped advisory lock serializes concurrent starts; the version
// rows prevent old CREATE TABLE statements from recreating retired tables.
func Migrate(ctx context.Context, pool *pgxpool.Pool) (err error) {
	if pool == nil {
		return fmt.Errorf("bot schema: nil pool")
	}
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin bot schema migration: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('fusion:bot-schema-v1'))`); err != nil {
		return fmt.Errorf("lock bot schema migration: %w", err)
	}
	if _, err = tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS fusion_bot_schema_versions (version integer PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return fmt.Errorf("create bot schema version ledger: %w", err)
	}
	if err = upgradeLegacy(ctx, tx); err != nil {
		return err
	}
	for _, retirement := range retirements {
		if err = applyVersion(ctx, tx, retirement.version, retirement.statements); err != nil {
			return err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit bot schema migration: %w", err)
	}
	return nil
}

// upgradeLegacy applies version 1: it creates the legacy assistant tables and
// renames them to the Bot names.
func upgradeLegacy(ctx context.Context, tx pgx.Tx) error {
	applied, err := versionApplied(ctx, tx, 1)
	if err != nil || applied {
		return err
	}
	var canonical, legacy bool
	if err = tx.QueryRow(ctx, `SELECT to_regclass('bot_identities') IS NOT NULL, to_regclass('agent_coworks') IS NOT NULL`).Scan(&canonical, &legacy); err != nil {
		return fmt.Errorf("inspect bot identity tables: %w", err)
	}
	if canonical {
		return fmt.Errorf("bot schema has canonical table without version ledger (legacy table present: %t)", legacy)
	}
	for _, path := range legacyMigrations {
		body, readErr := migrations.ReadFile(path)
		if readErr != nil {
			return fmt.Errorf("read %s: %w", path, readErr)
		}
		if _, execErr := tx.Exec(ctx, string(body)); execErr != nil {
			return fmt.Errorf("apply %s: %w", path, execErr)
		}
	}
	return applyVersion(ctx, tx, 1, []string{
		`ALTER TABLE agent_coworks RENAME TO bot_identities`,
		`ALTER TABLE agent_cowork_memories RENAME TO bot_memories`,
		`ALTER TABLE bot_memories RENAME COLUMN agent_cowork_id TO bot_identity_id`,
		`ALTER TABLE agent_cowork_routines RENAME TO agent_routines`,
		`ALTER TABLE agent_routines RENAME COLUMN agent_cowork_id TO bot_identity_id`,
		`ALTER TABLE agent_cowork_chat_allowlist RENAME TO bot_chat_allowlist`,
		`ALTER TABLE agent_cowork_workspace_policies RENAME TO bot_workspace_policies`,
	})
}

// applyVersion runs the statements of one version and records it, unless the
// ledger already has the version.
func applyVersion(ctx context.Context, tx pgx.Tx, version int, statements []string) error {
	applied, err := versionApplied(ctx, tx, version)
	if err != nil || applied {
		return err
	}
	for _, statement := range statements {
		if _, err = tx.Exec(ctx, statement); err != nil {
			return fmt.Errorf("upgrade bot schema to version %d (%s): %w", version, statement, err)
		}
	}
	if _, err = tx.Exec(ctx, `INSERT INTO fusion_bot_schema_versions(version) VALUES ($1)`, version); err != nil {
		return fmt.Errorf("record bot schema version %d: %w", version, err)
	}
	return nil
}

func versionApplied(ctx context.Context, tx pgx.Tx, version int) (bool, error) {
	var applied bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM fusion_bot_schema_versions WHERE version=$1)`, version).Scan(&applied); err != nil {
		return false, fmt.Errorf("read bot schema version: %w", err)
	}
	return applied, nil
}
