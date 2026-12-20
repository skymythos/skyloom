package notification

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
)

func TaskViewRevision(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, owner, workspace string) (string, error) {
	var trigger string
	err := db.QueryRow(ctx, `SELECT oid::text||':'||xmin::text FROM pg_trigger WHERE to_regclass('console_state_metadata') IS NOT NULL
        AND to_regclass('console_state_versions') IS NOT NULL
        AND to_regclass('console_state_topics') IS NOT NULL
        AND tgrelid=to_regclass('task_orchestration_records') AND tgname='console_state_changed'
          AND tgfoid=to_regprocedure('console_state_row_changed()') AND tgenabled IN ('O','A')
          AND tgtype=29 AND tgargs=$1`, []byte("tasks.summary\x00workspace\x00revision,updated_at\x00")).Scan(&trigger)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var epoch string
	var config, version int64
	err = db.QueryRow(ctx, `SELECT m.epoch,m.config_revision,coalesce(v.version,0)
        FROM console_state_metadata m CROSS JOIN console_state_topics t
        LEFT JOIN console_state_versions v ON v.topic=t.topic AND v.user_id='' AND v.workspace_id=$1
        WHERE m.singleton AND t.topic='tasks.summary' AND t.scope_kind='workspace'
        AND t.enabled AND t.producer_ready AND t.mode='notification'`, workspace).Scan(&epoch, &config, &version)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil || epoch == "" {
		return "", err
	}
	raw, err := json.Marshal([]any{"task-inbox-v1", owner, workspace, epoch, trigger, config, version})
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256(raw)
	return hex.EncodeToString(hash[:]), nil
}
