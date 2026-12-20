package nativereport

import (
	"context"
	"fmt"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/jackc/pgx/v5"
)

const reportCleanupSchema = `
CREATE TABLE IF NOT EXISTS fusion_work_report_objects (
 root_id text NOT NULL,group_id text NOT NULL,object_key text NOT NULL,
 PRIMARY KEY(root_id,object_key)
);
CREATE OR REPLACE FUNCTION fusion_guard_report_group_write() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE value jsonb; requested_group text; requested_root text;
BEGIN
 value := to_jsonb(NEW);
 requested_group := coalesce(value->>'group_id',value->'scope'->>'GroupID');
 requested_root := value->>'root_id';
 IF requested_group IS NOT NULL AND requested_group<>'' THEN
  PERFORM fusion_require_live_work_group(requested_group);
 END IF;
 IF requested_root IS NOT NULL AND requested_root<>'' THEN
  PERFORM fusion_require_live_work_root(requested_root);
 END IF;
 IF (requested_group IS NULL OR requested_group='') AND (requested_root IS NULL OR requested_root='') THEN
  RAISE EXCEPTION 'report write requires group or work identity' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END $$;`

var reportCleanupGuardTables = []string{
	"fusion_work_presentations", "fusion_work_reports", "fusion_work_material_inputs",
	"fusion_work_material_versions", "fusion_work_material_decisions", "fusion_work_intakes",
	"fusion_work_cards", "fusion_work_report_objects",
}

func (p Postgres) migrateGroupCleanup(ctx context.Context) error {
	repo, err := collaborationrun.NewPostgresRepository(p.Pool)
	if err != nil {
		return err
	}
	if err = repo.MigrateGroupCleanup(ctx); err != nil {
		return err
	}
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = tx.Exec(ctx, reportCleanupSchema); err != nil {
		return err
	}
	for _, table := range reportCleanupGuardTables {
		if err = installReportGuard(ctx, tx, table); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func installReportGuard(ctx context.Context, tx pgx.Tx, table string) error {
	query := fmt.Sprintf(`DROP TRIGGER IF EXISTS fusion_group_report_fence ON %s;
CREATE TRIGGER fusion_group_report_fence BEFORE INSERT OR UPDATE ON %s FOR EACH ROW EXECUTE FUNCTION fusion_guard_report_group_write()`, table, table)
	_, err := tx.Exec(ctx, query)
	return err
}

func (s *Service) storeBody(ctx context.Context, scope Scope, key string, body []byte, hash string) error {
	write := func() error {
		if _, err := s.Bodies.Put(ctx, key, body, "text/markdown; charset=utf-8"); err != nil {
			return err
		}
		stored, err := s.Bodies.Get(ctx, key, int64(len(body)))
		if err != nil {
			return err
		}
		if digest(stored) != hash {
			return ErrConflict
		}
		return nil
	}
	if guard, ok := s.Store.(interface {
		WriteBody(context.Context, Scope, string, func() error) error
	}); ok {
		return guard.WriteBody(ctx, scope, key, write)
	}
	return write()
}
