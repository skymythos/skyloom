package state

import (
	"context"
	"database/sql"
	"errors"
)

// LookupInbox 只读取同作用域、同键、同指纹的持久证据；不认领、不派发、不补写。
// 无应用回执且不属于当前处理者的命令保持结果未知，调用方不得据此自动重试。
func (s *Store) LookupInbox(ctx context.Context, scope, key, fingerprint string) (InboxEntry, error) {
	s.inboxMu.Lock()
	defer s.inboxMu.Unlock()
	var storedFingerprint, status string
	var response, applied []byte
	var generation uint64
	err := s.db.QueryRowContext(ctx, `SELECT i.fingerprint,i.status,i.response_json,r.snapshot_json,COALESCE(r.generation,0)
 FROM command_inbox i LEFT JOIN command_receipts r ON r.scope=i.scope AND r.idempotency_key=i.idempotency_key AND r.fingerprint=i.fingerprint
 WHERE i.scope=? AND i.idempotency_key=?`, scope, key).Scan(&storedFingerprint, &status, &response, &applied, &generation)
	if errors.Is(err, sql.ErrNoRows) {
		return InboxEntry{Result: InboxNotFound}, nil
	}
	if err != nil {
		return InboxEntry{}, err
	}
	if storedFingerprint != fingerprint {
		return InboxEntry{Result: InboxConflict}, nil
	}
	if status == "completed" {
		return InboxEntry{Result: InboxCompleted, ResponseJSON: response}, nil
	}
	return InboxEntry{Result: InboxInProgress, AppliedSnapshot: applied, AppliedGeneration: generation, OutcomeUnknown: len(applied) == 0 && !s.inboxOwned[scope+"\x00"+key]}, nil
}
