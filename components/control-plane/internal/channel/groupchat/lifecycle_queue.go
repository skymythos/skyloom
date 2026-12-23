package groupchat

import "context"

// PendingDissolutions includes groups that never created a runtime, so a restart
// between channel confirmation and sandbox destruction cannot skip their content.
func (s *Service) PendingDissolutions(ctx context.Context) ([]string, error) {
	rows, err := s.db.Query(ctx, `SELECT group_id FROM fusion_group_dissolutions WHERE purged_at IS NULL ORDER BY confirmed_at,group_id LIMIT 100`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Service) MarkDissolutionPurged(ctx context.Context, id string) error {
	_, err := s.db.Exec(ctx, `UPDATE fusion_group_dissolutions SET purged_at=COALESCE(purged_at,now()) WHERE group_id=$1`, id)
	return err
}
