package nativereport

import "context"

// GetWork 只供已核验 owner/群权限的内部投影使用。
func (p Postgres) GetWork(ctx context.Context, id string) (Work, error) {
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return Work{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var w Work
	err = tx.QueryRow(ctx, `SELECT r.id,coalesce(p.title,'调研工作'),r.conversation_id,r.state,coalesce(g.name,''),r.requirement_revision,r.updated_at FROM collaboration_roots r LEFT JOIN fusion_work_presentations p ON p.root_id=r.id LEFT JOIN fusion_group_chats g ON g.id=r.audience_id WHERE r.id=$1 AND r.contract_version=2`, id).Scan(&w.ID, &w.Title, &w.ConversationID, &w.State, &w.GroupName, &w.RequirementRevision, &w.UpdatedAt)
	if err != nil {
		return w, err
	}
	w.Phase, err = workPhase(ctx, tx, id)
	if err != nil {
		return w, err
	}
	w.Report, err = latestReport(ctx, tx, id)
	if err != nil {
		return w, err
	}
	w.Materials, err = workMaterials(ctx, tx, id, w.RequirementRevision)
	if err != nil {
		return w, err
	}
	return w, tx.Commit(ctx)
}
