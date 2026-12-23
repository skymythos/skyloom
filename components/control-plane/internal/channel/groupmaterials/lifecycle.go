package groupmaterials

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
)

// journalObject 在写入前登记所有对象，包括中断后尚未进入检查点的对象，供到期清理。
func (s *Service) journalObject(ctx context.Context, key string) error {
	return s.journalWritableObject(ctx, key)
}

// Cleanup 默认 30 天后销毁平台缓存，保留报告的来源元数据与已公开云文档。
// 先撤销缓存读取，再逐项删除；失败保留清理回执，下一轮继续，不假称已删除。
func (s *Service) Cleanup(ctx context.Context) error {
	deleter, ok := s.Bodies.(interface {
		Delete(context.Context, string) error
	})
	if !ok {
		return ErrUnavailable
	}
	var id string
	err := s.Pool.QueryRow(ctx, `UPDATE fusion_group_material_inputs SET state='purging' WHERE id=(SELECT id FROM fusion_group_material_inputs WHERE expires_at<=now() AND state<>'expired' AND (lease_until IS NULL OR lease_until<now()) ORDER BY expires_at LIMIT 1) RETURNING id`).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err = s.clearObjects(ctx, id, deleter.Delete); err != nil {
		return err
	}
	_, err = s.Pool.Exec(ctx, `UPDATE fusion_group_material_inputs SET state='expired',request='{}',execution_scope='{}',manifest_key='',lease_until=NULL WHERE id=$1 AND state='purging'`, id)
	if err != nil {
		return err
	}
	_, err = s.Pool.Exec(ctx, `UPDATE fusion_group_material_files SET raw_key='',result_key='',state='expired' WHERE input_id=$1`, id)
	return err
}

func (s *Service) clearObjects(ctx context.Context, id string, remove func(context.Context, string) error) error {
	rows, err := s.Pool.Query(ctx, `SELECT object_key FROM fusion_group_material_objects WHERE input_id=$1`, id)
	if err != nil {
		return err
	}
	keys := []string{}
	for rows.Next() {
		var key string
		if err = rows.Scan(&key); err != nil {
			rows.Close()
			return err
		}
		keys = append(keys, key)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, key := range keys {
		if err = remove(ctx, key); err != nil {
			return err
		}
		if _, err = s.Pool.Exec(ctx, `DELETE FROM fusion_group_material_objects WHERE input_id=$1 AND object_key=$2`, id, key); err != nil {
			return err
		}
	}
	return nil
}
