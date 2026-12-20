package nativereport

import (
	"context"
	"encoding/json"
	"errors"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/jackc/pgx/v5"
)

// MaterialByInput 按固定输入读版本，需求版本变化不会重选已发布报告的依据。
func (p Postgres) MaterialByInput(ctx context.Context, root, input string) (*gc.MaterialSummary, error) {
	var raw []byte
	err := p.Pool.QueryRow(ctx, `SELECT summary FROM fusion_work_material_versions WHERE root_id=$1 AND input_id=$2`, root, input).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var v gc.MaterialSummary
	err = json.Unmarshal(raw, &v)
	return &v, err
}

// bindMaterialVersion 在 Work 行锁内单独分配材料编号；同一需求可有材料 v1/v2。
// processing 的投影可更新，ready 的材料与 owner 决策固定后不能改写。
func bindMaterialVersion(ctx context.Context, tx pgx.Tx, s Scope, v *gc.MaterialSummary) error {
	var revision int64
	var raw []byte
	err := tx.QueryRow(ctx, `SELECT revision,summary FROM fusion_work_material_versions WHERE root_id=$1 AND input_id=$2`, s.RootID, v.InputID).Scan(&revision, &raw)
	if err == nil {
		var old gc.MaterialSummary
		if json.Unmarshal(raw, &old) != nil {
			return ErrInvalid
		}
		if old.Digest != "" && (old.Digest != v.Digest || (old.State == "ready" && old.AcceptedPartial != v.AcceptedPartial)) {
			return ErrConflict
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return err
	} else {
		if err = tx.QueryRow(ctx, `SELECT coalesce(max(revision),0)+1 FROM fusion_work_material_versions WHERE root_id=$1`, s.RootID).Scan(&revision); err != nil {
			return err
		}
	}
	v.Revision = revision
	raw, _ = json.Marshal(v)
	_, err = tx.Exec(ctx, `INSERT INTO fusion_work_material_versions(root_id,revision,input_id,summary) VALUES($1,$2,$3,$4) ON CONFLICT(root_id,input_id) DO UPDATE SET summary=excluded.summary`, s.RootID, revision, v.InputID, raw)
	return err
}
