package notificationconnection

import (
	"context"
	"encoding/json"
	"errors"
)

// ProtectURLs 原地加密旧版本的地址，保留版本号和投递去向；失败则停止启动。
// 每条记录独立提交，重启可接着迁移；密文写入与明文移除在同一事务内完成。
func (s PostgresStore) ProtectURLs(ctx context.Context, cipher Cipher) error {
	if cipher == nil {
		return ErrUnavailable
	}
	for {
		found, err := s.protectURL(ctx, cipher)
		if err != nil || !found {
			return err
		}
	}
}

func (s PostgresStore) protectURL(ctx context.Context, cipher Cipher) (bool, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	record, err := scan(tx.QueryRow(ctx, `SELECT body,ciphertext,key_version FROM notification_connection_revisions WHERE COALESCE(body->>'url','')<>'' LIMIT 1 FOR UPDATE`))
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	credentials, err := readCredentials(ctx, cipher, record)
	if err != nil {
		return false, err
	}
	ciphertext, err := cipher.Wrap(ctx, []byte(credentials.URL+"\n"+credentials.Secret), aad(record.Connection))
	if err != nil {
		return false, ErrUnavailable
	}
	body, err := json.Marshal(publicConnection(record.Connection))
	if err != nil {
		return false, err
	}
	_, err = tx.Exec(ctx, `UPDATE notification_connection_revisions SET body=$3,ciphertext=$4,key_version=$5 WHERE id=$1 AND revision=$2`, record.ID, record.Revision, body, ciphertext, cipher.Version())
	if err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}
