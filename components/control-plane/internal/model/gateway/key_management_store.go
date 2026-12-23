package llmgateway

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

const keyConfigColumns = "gateway_id,revision,enabled,provider,base_url,inference_url,scope,actor_user_id,quota,token_ciphertext,token_version,member_id"

func scanKeyConfig(row rowScanner) (keyConfig, error) {
	var c keyConfig
	err := row.Scan(&c.GatewayID, &c.Revision, &c.Enabled, &c.Provider, &c.BaseURL, &c.inferenceURL, &c.Scope, &c.UserID, &c.Quota, &c.ciphertext, &c.keyVersion, &c.MemberID)
	if errors.Is(err, pgx.ErrNoRows) {
		return keyConfig{}, ErrNotFound
	}
	return c, err
}

func (r *PostgresRepository) keyConfig(ctx context.Context, id string) (keyConfig, error) {
	return scanKeyConfig(r.query.QueryRow(ctx, "SELECT "+keyConfigColumns+" FROM llm_gateway_key_management WHERE gateway_id=$1", id))
}

func (r *PostgresRepository) saveKeyConfig(ctx context.Context, c keyConfig) (keyConfig, error) {
	row := r.query.QueryRow(ctx, `INSERT INTO llm_gateway_key_management (`+keyConfigColumns+`)
		VALUES($1,1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) ON CONFLICT(gateway_id) DO UPDATE SET revision=llm_gateway_key_management.revision+1,
		enabled=$2,provider=$3,base_url=$4,inference_url=$5,scope=$6,actor_user_id=$7,quota=$8,token_ciphertext=$9,token_version=$10,member_id=$11
		WHERE llm_gateway_key_management.revision=$12 RETURNING `+keyConfigColumns,
		c.GatewayID, c.Enabled, c.Provider, c.BaseURL, c.inferenceURL, c.Scope, c.UserID, c.Quota, c.ciphertext, c.keyVersion, c.MemberID, c.Revision)
	saved, err := scanKeyConfig(row)
	if errors.Is(err, ErrNotFound) {
		return keyConfig{}, ErrRevisionConflict
	}
	return saved, err
}

func (r *PostgresRepository) keyConfigIDs(ctx context.Context) ([]string, error) {
	rows, err := r.query.Query(ctx, "SELECT gateway_id FROM llm_gateway_key_management ORDER BY gateway_id")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

const deliveryColumns = "gateway_id,subject_id,generation,attempted,key_id,key_ciphertext,key_version,credential_revision,suspended,retiring,problem,remote_member_id,replacing,suspending"

func (r *PostgresRepository) keyDeliveries(ctx context.Context, gatewayID string) ([]keyDelivery, error) {
	rows, err := r.query.Query(ctx, "SELECT "+deliveryColumns+" FROM llm_gateway_key_deliveries WHERE gateway_id=$1 ORDER BY updated_at,subject_id", gatewayID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanKeyDelivery)
}

func scanKeyDelivery(row pgx.CollectableRow) (keyDelivery, error) {
	var d keyDelivery
	err := row.Scan(&d.gatewayID, &d.subjectID, &d.generation, &d.attempted, &d.keyID, &d.ciphertext, &d.keyVersion, &d.credentialRevision, &d.suspended, &d.retiring, &d.problem, &d.remoteMemberID, &d.replacing, &d.suspending)
	return d, err
}

func (r *PostgresRepository) saveKeyDelivery(ctx context.Context, d keyDelivery) error {
	_, err := r.query.Exec(ctx, `INSERT INTO llm_gateway_key_deliveries (`+deliveryColumns+`)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14) ON CONFLICT(gateway_id,subject_id) DO UPDATE SET
		generation=$3,attempted=$4,key_id=$5,key_ciphertext=$6,key_version=$7,credential_revision=$8,suspended=$9,retiring=$10,problem=$11,
		remote_member_id=$12,replacing=$13,suspending=$14,updated_at=now()`,
		d.gatewayID, d.subjectID, d.generation, d.attempted, d.keyID, d.ciphertext, d.keyVersion, d.credentialRevision, d.suspended, d.retiring, d.problem, d.remoteMemberID, d.replacing, d.suspending)
	return err
}

func (r *PostgresRepository) keyDeliveryCounts(ctx context.Context, id string) (ready, pending, failed int, err error) {
	err = r.query.QueryRow(ctx, `SELECT count(*) FILTER (WHERE problem='' AND NOT suspended AND credential_revision>0 AND NOT replacing AND NOT suspending),
		count(*) FILTER (WHERE problem='' AND NOT suspended AND (credential_revision=0 OR replacing OR suspending)), count(*) FILTER (WHERE problem<>'')
		FROM llm_gateway_key_deliveries WHERE gateway_id=$1`, id).Scan(&ready, &pending, &failed)
	return
}

var errKeyManagementBusy = errors.New("gateway key management is busy")

// withKeyManagementLock 保证跨副本只执行一次远端创建或配置修改。
// 通过独立连接持锁，远端调用期间可以在连接池中单独提交交付回执。
func (r *PostgresRepository) withKeyManagementLock(ctx context.Context, id string, execute func() error) error {
	conn, err := pgx.ConnectConfig(ctx, r.pool.Config().ConnConfig.Copy())
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	var locked bool
	err = conn.QueryRow(ctx, "SELECT pg_try_advisory_lock(hashtextextended($1,0))", "llm-gateway-key-management:"+id).Scan(&locked)
	if err != nil {
		return err
	}
	if !locked {
		return errKeyManagementBusy
	}
	return execute()
}
