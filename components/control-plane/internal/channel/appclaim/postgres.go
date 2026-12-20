// Package appclaim 维护新旧 IM 入口共用的外部应用占用权。
package appclaim

import (
	"context"
	_ "embed"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed claims.sql
var schema string

// Migrate 在连接表的同一事务内安装占用约束并核对存量记录。
// 数据库触发器使仍在运行的旧版本写入也受约束。旧记录冲突时整体失败，
// 不静默停用、改绑或删除。停用仍占用应用；旧连接删除或新连接 revoked 才释放。
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(716236008401)`); err != nil {
		return err
	}
	var tables []string
	for _, table := range []string{"im_bot_connections", "role_im_connections", "autopilot_im_connections"} {
		var exists bool
		if err = tx.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, "public."+table).Scan(&exists); err != nil {
			return err
		}
		if exists {
			// 表名仅来自上面的封闭集合。先阻止并行写，再回填与安装触发器。
			if _, err = tx.Exec(ctx, `LOCK TABLE `+pgx.Identifier{"public", table}.Sanitize()+` IN SHARE ROW EXCLUSIVE MODE`); err != nil {
				return err
			}
			tables = append(tables, table)
		}
	}
	if _, err = tx.Exec(ctx, schema); err != nil {
		return fmt.Errorf("create IM application claims: %w", err)
	}
	for _, table := range tables {
		name := pgx.Identifier{"public", table}.Sanitize()
		family, active := "provider", "true"
		switch table {
		case "role_im_connections":
			family, active = "provider_family", "management_state <> 'revoked'"
		case "autopilot_im_connections":
			family, active = "provider_family", "revoked_at IS NULL"
		}
		if _, err = tx.Exec(ctx, `SELECT fusion_claim_im_application($1, id::text, `+family+`, app_id, `+active+`) FROM `+name+` ORDER BY id`, table); err != nil {
			return fmt.Errorf("reconcile existing IM application claims for %s: %w", table, err)
		}
		if _, err = tx.Exec(ctx, `CREATE OR REPLACE TRIGGER fusion_im_application_claim AFTER INSERT OR UPDATE OR DELETE ON `+name+` FOR EACH ROW EXECUTE FUNCTION fusion_im_application_claim_trigger()`); err != nil {
			return fmt.Errorf("install IM application claim trigger: %w", err)
		}
	}
	if err = reconcileEnterpriseConnectorClaims(ctx, tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func reconcileEnterpriseConnectorClaims(ctx context.Context, tx pgx.Tx) error {
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT to_regclass('enterprise_connector.provider_configs') IS NOT NULL`).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return nil
	}
	if _, err := tx.Exec(ctx, `LOCK TABLE enterprise_connector.provider_configs IN SHARE ROW EXCLUSIVE MODE`); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `SELECT fusion_claim_im_application('enterprise_connector_provider_configs', organization_id::text || ':' || id, lower(btrim(id)), app_id, btrim(app_id) <> '' AND (message_enabled OR login_enabled OR content_enabled OR lark_cli_enabled)) FROM enterprise_connector.provider_configs WHERE lower(btrim(id)) IN ('lark', 'feishu', 'slack', 'wecom', 'dingtalk') ORDER BY organization_id, id`); err != nil {
		return fmt.Errorf("reconcile existing IM application claims for enterprise_connector.provider_configs: %w", err)
	}
	if _, err := tx.Exec(ctx, `CREATE OR REPLACE TRIGGER fusion_enterprise_connector_im_claim AFTER INSERT OR UPDATE OR DELETE ON enterprise_connector.provider_configs FOR EACH ROW EXECUTE FUNCTION fusion_claim_enterprise_connector_im_app()`); err != nil {
		return fmt.Errorf("install enterprise connector IM application claim trigger: %w", err)
	}
	return nil
}
