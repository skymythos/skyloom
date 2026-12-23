package nativereport

import (
	"context"
	"encoding/json"
	"errors"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/jackc/pgx/v5"
)

type MaterialDecision struct {
	WorkspaceID      string `json:"workspaceId"`
	WorkID           string `json:"workId"`
	CommandID        string `json:"commandId"`
	InputID          string `json:"inputId"`
	ExpectedRevision int64  `json:"expectedRevision"`
	Action           string `json:"action"`
}

func (q MaterialDecision) Valid() bool {
	return q.WorkspaceID != "" && q.WorkID != "" && q.CommandID != "" && len(q.CommandID) <= 200 && q.InputID != "" && q.ExpectedRevision > 0 && (q.Action == "accept_partial" || q.Action == "retry")
}

// DecideMaterials 只允许 owner 改变待处理输入；重放读取原决策，过期版本不能操作新材料。
func (p Postgres) DecideMaterials(ctx context.Context, s Scope, q MaterialDecision, next *gc.MaterialSummary) error {
	if !validMaterialDecision(q, next) {
		return ErrInvalid
	}
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err = lockWork(ctx, tx, s); err != nil {
		return err
	}
	raw, _ := json.Marshal(q)
	fingerprint := digest(raw)
	replay, err := decisionReplay(ctx, tx, q, fingerprint)
	if err != nil {
		return err
	}
	if replay {
		return tx.Commit(ctx)
	}
	if err = activeMaterialDecision(ctx, tx, q); err != nil {
		return err
	}
	phase, err := decisionPhase(q, next)
	if err != nil {
		return err
	}
	if err = bindMaterialVersion(ctx, tx, s, next); err != nil {
		return err
	}
	if err = saveMaterialDecision(ctx, tx, q, next, phase, fingerprint); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func decisionReplay(ctx context.Context, tx pgx.Tx, q MaterialDecision, fingerprint string) (bool, error) {
	var prior string
	err := tx.QueryRow(ctx, `SELECT fingerprint FROM fusion_work_material_decisions WHERE root_id=$1 AND command_id=$2`, q.WorkID, q.CommandID).Scan(&prior)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if prior != fingerprint {
		return false, ErrConflict
	}
	return true, nil
}
func activeMaterialDecision(ctx context.Context, tx pgx.Tx, q MaterialDecision) error {
	var revision int64
	err := tx.QueryRow(ctx, `SELECT v.revision FROM fusion_work_material_versions v JOIN fusion_work_intakes i ON i.material_input_id=v.input_id AND i.root_id=v.root_id JOIN collaboration_roots r ON r.id=i.root_id WHERE v.root_id=$1 AND v.input_id=$2 AND i.phase='waiting_input' AND r.state='active' FOR UPDATE OF i`, q.WorkID, q.InputID).Scan(&revision)
	if err != nil || revision != q.ExpectedRevision {
		return ErrConflict
	}
	return nil
}
func decisionPhase(q MaterialDecision, next *gc.MaterialSummary) (string, error) {
	if q.Action == "retry" {
		return "processing", nil
	}
	if next.InputID != q.InputID {
		return "", ErrInvalid
	}
	next.State = "ready"
	next.AcceptedPartial = true
	return "ready", nil
}

func (p Postgres) MaterialDecisionReplay(ctx context.Context, q MaterialDecision) (bool, error) {
	var fingerprint string
	err := p.Pool.QueryRow(ctx, `SELECT fingerprint FROM fusion_work_material_decisions WHERE root_id=$1 AND command_id=$2`, q.WorkID, q.CommandID).Scan(&fingerprint)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	raw, _ := json.Marshal(q)
	if fingerprint != digest(raw) {
		return false, ErrConflict
	}
	return true, nil
}

func saveMaterialDecision(ctx context.Context, tx pgx.Tx, q MaterialDecision, next *gc.MaterialSummary, phase, fingerprint string) error {
	_, err := tx.Exec(ctx, `UPDATE fusion_work_intakes SET material_input_id=$3,phase=$4,decision_id=$5,decision_digest=$6,updated_at=now() WHERE root_id=$1 AND material_input_id=$2 AND phase='waiting_input'`, q.WorkID, q.InputID, next.InputID, phase, q.CommandID, fingerprint)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO fusion_work_material_decisions(root_id,command_id,fingerprint) VALUES($1,$2,$3)`, q.WorkID, q.CommandID, fingerprint)
	if err != nil {
		return err
	}
	return nil
}

func validMaterialDecision(q MaterialDecision, next *gc.MaterialSummary) bool {
	return q.Valid() && next != nil
}
