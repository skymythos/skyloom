package interaction

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"time"
)

//go:embed migrations/003_deliveries.sql
var deliveryMigration string

func (s *PostgresStore) MigrateDeliveries(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, deliveryMigration)
	return err
}
func (s *PostgresStore) PlanDeliveries(ctx context.Context, event NotificationEvent, targets []DeliveryTarget) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `INSERT INTO interaction_notification_plans(workspace_id,source_key) VALUES($1,$2) ON CONFLICT DO NOTHING`, event.WorkspaceID, event.SourceKey)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(event)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 1 {
		for _, target := range targets {
			targetRaw, e := json.Marshal(target)
			if e != nil {
				return e
			}
			_, err = tx.Exec(ctx, `INSERT INTO interaction_notification_deliveries(id,workspace_id,source_key,target_key,target,event,desired_revision) VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT DO NOTHING`, uuid.NewString(), event.WorkspaceID, event.SourceKey, target.Key, targetRaw, raw, event.Revision)
			if err != nil {
				return err
			}
		}
	}
	// 锁定计划使首次创建和修订串行；过期 revision 不能覆盖新视图，sending 的租约保持有效。
	_, err = tx.Exec(ctx, `SELECT 1 FROM interaction_notification_plans WHERE workspace_id=$1 AND source_key=$2 FOR UPDATE`, event.WorkspaceID, event.SourceKey)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE interaction_notification_deliveries SET event=$3,desired_revision=$4,state=CASE WHEN state IN ('sending','unknown','suppressed') THEN state ELSE 'pending' END,available_at=now() WHERE workspace_id=$1 AND source_key=$2 AND desired_revision<$4`, event.WorkspaceID, event.SourceKey, raw, event.Revision)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}
func (s *PostgresStore) ClaimDelivery(ctx context.Context, ttl time.Duration) (NotificationDelivery, error) {
	if ttl <= 0 || ttl > 5*time.Minute {
		return NotificationDelivery{}, ErrInvalid
	}
	var d NotificationDelivery
	var event, target []byte
	err := s.pool.QueryRow(ctx, `WITH candidate AS (SELECT id,state IN ('sending','unknown') AS recovered FROM interaction_notification_deliveries WHERE state IN ('pending','sending','failed','unknown') AND available_at<=now() AND (lease_until IS NULL OR lease_until<=now()) ORDER BY available_at,id FOR UPDATE SKIP LOCKED LIMIT 1) UPDATE interaction_notification_deliveries d SET sending_event=CASE WHEN d.state IN ('sending','unknown') THEN d.sending_event ELSE d.event END,state='sending',lease_token=$1,lease_until=now()+$2*interval '1 second',attempts=attempts+1 FROM candidate c WHERE d.id=c.id RETURNING d.id,d.sending_event,d.target,d.sent_revision,d.attempts,d.lease_token,d.destination_receipt,c.recovered`, uuid.NewString(), ttl.Seconds()).Scan(&d.ID, &event, &target, &d.SentRevision, &d.Attempts, &d.LeaseToken, &d.Receipt, &d.Recovered)
	if errors.Is(err, pgx.ErrNoRows) {
		return d, ErrNotFound
	}
	if err != nil {
		return d, err
	}
	if err = json.Unmarshal(event, &d.Event); err != nil {
		return d, err
	}
	err = json.Unmarshal(target, &d.Target)
	d.State = "sending"
	return d, err
}
func (s *PostgresStore) FinishDelivery(ctx context.Context, d NotificationDelivery, state string, receipt json.RawMessage, code string, delay time.Duration) error {
	if state != "delivered" && state != "failed" && state != "unknown" && state != "suppressed" || state == "delivered" && !validPayload(receipt) {
		return ErrInvalid
	}
	tag, err := s.pool.Exec(ctx, `UPDATE interaction_notification_deliveries SET state=CASE WHEN $3='delivered' AND desired_revision>$4 THEN 'pending' ELSE $3 END,sent_revision=CASE WHEN $3='delivered' THEN $4 ELSE sent_revision END,destination_receipt=COALESCE($5,destination_receipt),failure_code=$6,available_at=CASE WHEN $3='delivered' AND desired_revision>$4 THEN now() ELSE now()+$7*interval '1 second' END,lease_token='',lease_until=NULL WHERE id=$1 AND lease_token=$2 AND lease_until>now() AND state='sending'`, d.ID, d.LeaseToken, state, d.Event.Revision, nullableJSON(receipt), code, delay.Seconds())
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrLeaseLost
	}
	return nil
}
