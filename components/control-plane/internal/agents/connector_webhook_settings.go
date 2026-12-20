package agentsservice

import (
	"context"
	"errors"
	"math"

	"github.com/jackc/pgx/v5"
)

// ConnectorWebhookSettings 是部署级 Connector 的 Webhook 开关及并发版本。
type ConnectorWebhookSettings struct {
	ConnectorID string `json:"connectorId"`
	Enabled     bool   `json:"enabled"`
	Revision    uint64 `json:"revision"`
}

func (s PostgresStore) migrateConnectorWebhookSettings(ctx context.Context) error {
	_, err := s.Pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS cowork_connector_webhook_settings (connector_id text PRIMARY KEY, enabled boolean NOT NULL, revision bigint NOT NULL)`)
	return err
}

// WebhookSettings 返回当前设置；不存在时返回关闭、版本零的默认值。
func (q *EventQueue) WebhookSettings(ctx context.Context, connectorID string) (ConnectorWebhookSettings, error) {
	settings := ConnectorWebhookSettings{ConnectorID: connectorID}
	if q == nil || q.Store.Pool == nil {
		return settings, ErrUnavailable
	}
	if connectorID == "" {
		return settings, ErrInvalid
	}
	err := q.Store.Pool.QueryRow(ctx, `SELECT enabled,revision FROM cowork_connector_webhook_settings WHERE connector_id=$1`, connectorID).Scan(&settings.Enabled, &settings.Revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return settings, nil
	}
	return settings, err
}

// SaveWebhookSettings 以 expected 版本原子更新开关；版本不匹配返回 ErrConflict。
func (q *EventQueue) SaveWebhookSettings(ctx context.Context, connectorID string, enabled bool, expected uint64) (ConnectorWebhookSettings, error) {
	settings := ConnectorWebhookSettings{ConnectorID: connectorID, Enabled: enabled, Revision: expected + 1}
	if q == nil || q.Store.Pool == nil {
		return ConnectorWebhookSettings{}, ErrUnavailable
	}
	if connectorID == "" || expected >= math.MaxInt64 {
		return ConnectorWebhookSettings{}, ErrInvalid
	}
	var err error
	if expected == 0 {
		err = q.Store.Pool.QueryRow(ctx, `INSERT INTO cowork_connector_webhook_settings(connector_id,enabled,revision) VALUES($1,$2,1) ON CONFLICT DO NOTHING RETURNING revision`, connectorID, enabled).Scan(&settings.Revision)
	} else {
		err = q.Store.Pool.QueryRow(ctx, `UPDATE cowork_connector_webhook_settings SET enabled=$2,revision=revision+1 WHERE connector_id=$1 AND revision=$3 RETURNING revision`, connectorID, enabled, expected).Scan(&settings.Revision)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return ConnectorWebhookSettings{}, ErrConflict
	}
	if err != nil {
		return ConnectorWebhookSettings{}, err
	}
	return settings, nil
}
