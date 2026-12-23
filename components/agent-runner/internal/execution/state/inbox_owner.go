package state

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// command-inbox.lock 的内核锁只在 Store 生命周期内持有。进程退出后锁自动
// 释放；新实例不能以超时或数据库重开为依据抢占仍存活的命令处理者。
func (s *Store) lockInboxOwner() error {
	if s.inboxClosed {
		return sql.ErrConnDone
	}
	if s.inboxLock != nil {
		return nil
	}
	file, err := os.OpenFile(filepath.Join(filepath.Dir(s.path), "command-inbox.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	if err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		file.Close()
		return err
	}
	s.inboxLock = file
	s.inboxOwned = map[string]bool{}
	return nil
}

// MarkInboxDispatch 在调用可能产生副作用的业务入口之前提交。崩溃后仅
// reserved 能安全重领；dispatching 必须依靠应用回执，不能猜测尚未执行。
func (s *Store) MarkInboxDispatch(ctx context.Context, scope, key, fingerprint string) error {
	s.inboxMu.Lock()
	defer s.inboxMu.Unlock()
	if err := s.lockInboxOwner(); err != nil {
		return err
	}
	if !s.inboxOwned[scope+"\x00"+key] {
		return errors.New("command reservation is not owned")
	}
	result, err := s.db.ExecContext(ctx, `UPDATE command_dispatch SET phase='dispatching' WHERE scope=? AND idempotency_key=? AND phase='reserved' AND EXISTS (SELECT 1 FROM command_inbox i WHERE i.scope=command_dispatch.scope AND i.idempotency_key=command_dispatch.idempotency_key AND i.fingerprint=? AND i.status='processing')`, scope, key, fingerprint)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return errors.New("command reservation is missing")
	}
	return nil
}
