package documentsync

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// TaskRepository 提供平台许可和根写入屏障。变更回调只变换状态，不执行外部I/O。
// WithRootWrite中的同根嵌套调用复用屏障；不允许嵌套获取另一根的屏障。
type TaskRepository interface {
	Repository
	ListRecentRuns(context.Context, string, int) ([]SyncRun, error)
	ListCapabilities(context.Context) ([]Capability, error)
	SaveCapability(context.Context, Capability, uint64) (Capability, error)
	WithRootWrite(context.Context, string, func(context.Context) error) error
	MutateRoot(context.Context, string, func(SourceRoot) (SourceRoot, error)) (SourceRoot, error)
}

func (r *PostgresRepository) ListCapabilities(ctx context.Context) ([]Capability, error) {
	rows, err := r.pool.Query(ctx, `SELECT connector_id,document_sync_enabled,revision FROM document_sync_capabilities ORDER BY connector_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Capability{}
	for rows.Next() {
		var value Capability
		if err = rows.Scan(&value.ConnectorID, &value.DocumentSyncEnabled, &value.Revision); err != nil {
			return nil, err
		}
		result = append(result, value)
	}
	return result, rows.Err()
}

func (r *PostgresRepository) SaveCapability(ctx context.Context, value Capability, expected uint64) (Capability, error) {
	if blank(value.ConnectorID) {
		return Capability{}, ErrInvalid
	}
	var row pgx.Row
	if expected == 0 {
		row = r.pool.QueryRow(ctx, `INSERT INTO document_sync_capabilities(connector_id,document_sync_enabled,revision) VALUES($1,$2,1) ON CONFLICT DO NOTHING RETURNING revision`, value.ConnectorID, value.DocumentSyncEnabled)
	} else {
		row = r.pool.QueryRow(ctx, `UPDATE document_sync_capabilities SET document_sync_enabled=$2,revision=revision+1 WHERE connector_id=$1 AND revision=$3 RETURNING revision`, value.ConnectorID, value.DocumentSyncEnabled, expected)
	}
	if err := row.Scan(&value.Revision); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Capability{}, ErrRevision
		}
		return Capability{}, err
	}
	return value, nil
}

var _ TaskRepository = (*PostgresRepository)(nil)
