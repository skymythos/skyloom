package groupmaterials

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
)

// DeleteGroupData 删除已解散群的专属材料缓存与正文，不等待 TTL。
// executionIDs/snapshotIDs 必须由调用者在删除权威群关联前精确取出，不能传用户、工作区或会话前缀。
// 调用者先持久 fence 群的新工作；本方法在 input 行锁内撤销材料读取与写入，
// 已开始的正文写入先完成，晚到的 Put 被拒绝。正文删除失败时保留 journal 和 purging 回执供重试。
func (s *Service) DeleteGroupData(ctx context.Context, groupID string, executionIDs, snapshotIDs []string) error {
	if !validMaterialPurge(groupID, executionIDs, snapshotIDs) {
		return ErrInvalid
	}
	if len(executionIDs) == 0 && len(snapshotIDs) == 0 {
		return nil
	}
	deleter, ok := s.Bodies.(interface {
		Delete(context.Context, string) error
	})
	if !ok {
		return ErrUnavailable
	}
	if err := s.fenceMaterialScopes(ctx, groupID, executionIDs, snapshotIDs); err != nil {
		return err
	}
	ids, err := s.groupInputIDs(ctx, executionIDs, snapshotIDs)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err = s.purgeMaterialInput(ctx, id, deleter.Delete); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) purgeMaterialInput(ctx context.Context, id string, deleteBody func(context.Context, string) error) error {
	if err := s.fenceMaterialInput(ctx, id); err != nil {
		return err
	}
	if err := s.journalInputReferences(ctx, id); err != nil {
		return err
	}
	remove := func(ctx context.Context, key string) error {
		owner, err := materialObjectInputID(key)
		if err != nil || owner != id {
			return ErrInvalid
		}
		return deleteBody(ctx, key)
	}
	if err := s.clearObjects(ctx, id, remove); err != nil {
		return err
	}
	return s.deleteMaterialMetadata(ctx, id)
}

func validMaterialPurge(groupID string, executions, snapshots []string) bool {
	return strings.TrimSpace(groupID) != "" && validPurgeIDs(executions) && validPurgeIDs(snapshots)
}

func validPurgeIDs(ids []string) bool {
	for _, id := range ids {
		if strings.TrimSpace(id) == "" {
			return false
		}
	}
	return true
}

func (s *Service) groupInputIDs(ctx context.Context, executions, snapshots []string) ([]string, error) {
	rows, err := s.Pool.Query(ctx, `SELECT id FROM fusion_group_material_inputs WHERE execution_id=ANY($1::text[]) OR snapshot_id=ANY($2::text[]) ORDER BY id`, executions, snapshots)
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

func (s *Service) fenceMaterialInput(ctx context.Context, id string) error {
	// UPDATE 与 writeGroupObject 的 FOR UPDATE 冲突；获得锁即证明此前的 Put 已结束。
	_, err := s.Pool.Exec(ctx, `UPDATE fusion_group_material_inputs SET state='purging',lease_token='',lease_until=NULL,updated_at=now() WHERE id=$1`, id)
	return err
}

func (s *Service) journalInputReferences(ctx context.Context, id string) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO fusion_group_material_objects(input_id,object_key)
 SELECT id,manifest_key FROM fusion_group_material_inputs WHERE id=$1 AND manifest_key<>''
 UNION SELECT input_id,raw_key FROM fusion_group_material_files WHERE input_id=$1 AND raw_key<>''
 UNION SELECT input_id,result_key FROM fusion_group_material_files WHERE input_id=$1 AND result_key<>''
 ON CONFLICT DO NOTHING`, id)
	return err
}

func (s *Service) deleteMaterialMetadata(ctx context.Context, id string) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = tx.Exec(ctx, "DELETE FROM fusion_group_material_files WHERE input_id=$1", id); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, "DELETE FROM fusion_group_material_inputs WHERE id=$1 AND state='purging'", id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func materialObjectInputID(key string) (string, error) {
	parts := strings.Split(key, "/")
	if len(parts) != 5 || parts[0] != "org" || parts[1] != "group-materials" {
		return "", ErrInvalid
	}
	id := parts[2]
	if id == "inputs" {
		id = parts[3]
	} else if parts[3] != "raw" && parts[3] != "results" {
		return "", ErrInvalid
	}
	if !safeMaterialSegment(id) || !safeMaterialSegment(parts[4]) {
		return "", ErrInvalid
	}
	return id, nil
}

func safeMaterialSegment(value string) bool {
	return value != "" && value != "." && value != ".." && !strings.Contains(value, `\`)
}

// journalWritableObject 在共享行锁内登记并先独立提交，不能在正文写入失败时回滚 journal。
// 随后的写事务会重新检查 state；若清理抢先获得锁，登记可被删除，正文不会再次写入。
func (s *Service) journalWritableObject(ctx context.Context, key string) error {
	id, err := materialObjectInputID(key)
	if err != nil {
		return err
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err = materialInputWritable(ctx, tx, id, false); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO fusion_group_material_objects(input_id,object_key) VALUES($1,$2) ON CONFLICT DO NOTHING`, id, key)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func materialInputWritable(ctx context.Context, tx pgx.Tx, id string, exclusive bool) error {
	query := "SELECT state FROM fusion_group_material_inputs WHERE id=$1 FOR SHARE"
	if exclusive {
		query = "SELECT state FROM fusion_group_material_inputs WHERE id=$1 FOR UPDATE"
	}
	var state string
	err := tx.QueryRow(ctx, query, id).Scan(&state)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrExpired
	}
	if err != nil {
		return err
	}
	if state != "pending" {
		return ErrExpired
	}
	return nil
}

func (s *Service) writeGroupObject(ctx context.Context, key string, write func() error) error {
	if err := s.journalObject(ctx, key); err != nil {
		return err
	}
	id, err := materialObjectInputID(key)
	if err != nil {
		return err
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err = materialInputWritable(ctx, tx, id, true); err != nil {
		return err
	}
	// 跨正文 I/O 持锁是为保证解散后无晚到 Put；journal 已先提交，不受本事务失败影响。
	writeErr := write()
	return errors.Join(writeErr, tx.Commit(ctx))
}
