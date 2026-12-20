package nativereport

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
)

func workPhase(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, root string) (string, error) {
	var phase string
	err := q.QueryRow(ctx, `SELECT phase FROM fusion_work_intakes WHERE root_id=$1 ORDER BY updated_at DESC,execution_id DESC LIMIT 1`, root).Scan(&phase)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return phase, err
}
