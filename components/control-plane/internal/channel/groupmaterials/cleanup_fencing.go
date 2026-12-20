package groupmaterials

import (
	"cmp"
	"context"
	"slices"

	"github.com/jackc/pgx/v5"
)

// purgeScopeSchema 只保留无正文的去重身份。旧 worker 重新 claim 或迟到 Enqueue
// 都会先取得同一 scope 的共享锁；清理取得排他锁后，任何 input INSERT 都被永久拒绝。
const purgeScopeSchema = `CREATE TABLE IF NOT EXISTS fusion_group_material_scopes (
 scope_kind TEXT NOT NULL CHECK(scope_kind IN ('execution','snapshot')),
 scope_id TEXT NOT NULL CHECK(scope_id<>''),
 group_chat_id TEXT NOT NULL DEFAULT '',
 purged_at TIMESTAMPTZ,
 PRIMARY KEY(scope_kind,scope_id)
);
CREATE OR REPLACE FUNCTION fusion_group_material_input_fence() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
 kind TEXT;
 scope_value TEXT;
 purged TIMESTAMPTZ;
BEGIN
 FOREACH kind IN ARRAY ARRAY['execution','snapshot'] LOOP
  scope_value := CASE kind WHEN 'execution' THEN NEW.execution_id ELSE NEW.snapshot_id END;
  INSERT INTO fusion_group_material_scopes(scope_kind,scope_id) VALUES(kind,scope_value) ON CONFLICT DO NOTHING;
  SELECT purged_at INTO purged FROM fusion_group_material_scopes WHERE scope_kind=kind AND scope_id=scope_value FOR SHARE;
  IF purged IS NOT NULL THEN
   RAISE EXCEPTION 'group material scope is purged' USING ERRCODE='55000',CONSTRAINT='fusion_group_materials_purged';
  END IF;
 END LOOP;
 RETURN NEW;
END
$$;
DROP TRIGGER IF EXISTS fusion_group_material_scope_fence ON fusion_group_material_inputs;
CREATE TRIGGER fusion_group_material_scope_fence BEFORE INSERT OR UPDATE OF execution_id,snapshot_id
 ON fusion_group_material_inputs FOR EACH ROW EXECUTE FUNCTION fusion_group_material_input_fence();`

type materialPurgeScope struct{ kind, id string }

func (s *Service) fenceMaterialScopes(ctx context.Context, groupID string, executions, snapshots []string) error {
	var scopes []materialPurgeScope
	for _, id := range executions {
		scopes = append(scopes, materialPurgeScope{kind: "execution", id: id})
	}
	for _, id := range snapshots {
		scopes = append(scopes, materialPurgeScope{kind: "snapshot", id: id})
	}
	slices.SortFunc(scopes, func(a, b materialPurgeScope) int {
		if order := cmp.Compare(a.kind, b.kind); order != 0 {
			return order
		}
		return cmp.Compare(a.id, b.id)
	})
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	for _, scope := range scopes {
		if err = markMaterialScope(ctx, tx, groupID, scope); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func markMaterialScope(ctx context.Context, tx pgx.Tx, groupID string, scope materialPurgeScope) error {
	_, err := tx.Exec(ctx, `INSERT INTO fusion_group_material_scopes(scope_kind,scope_id) VALUES($1,$2) ON CONFLICT DO NOTHING`, scope.kind, scope.id)
	if err != nil {
		return err
	}
	var owner string
	err = tx.QueryRow(ctx, `SELECT group_chat_id FROM fusion_group_material_scopes WHERE scope_kind=$1 AND scope_id=$2 FOR UPDATE`, scope.kind, scope.id).Scan(&owner)
	if err != nil {
		return err
	}
	if owner != "" && owner != groupID {
		return ErrInvalid
	}
	_, err = tx.Exec(ctx, `UPDATE fusion_group_material_scopes SET group_chat_id=$3,purged_at=coalesce(purged_at,now()) WHERE scope_kind=$1 AND scope_id=$2`, scope.kind, scope.id, groupID)
	return err
}
