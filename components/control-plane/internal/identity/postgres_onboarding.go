package identity

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

const onboardingColumns = "user_id::text,version,setup_completed,tour_completed,tour_dismissed,revision,updated_at"

func scanOnboarding(row pgx.Row) (AccountOnboarding, error) {
	var value AccountOnboarding
	err := row.Scan(&value.UserID, &value.Version, &value.SetupCompleted, &value.TourCompleted, &value.TourDismissed, &value.Revision, &value.UpdatedAt)
	return value, err
}

// GetAccountOnboarding 只读取指定账户的记录；不存在返回 ErrNotFound。
func (r *PostgresRepository) GetAccountOnboarding(ctx context.Context, userID string) (AccountOnboarding, error) {
	value, err := scanOnboarding(r.query.QueryRow(ctx, "SELECT "+onboardingColumns+" FROM account_onboarding WHERE user_id=$1", userID))
	if errors.Is(err, pgx.ErrNoRows) {
		return AccountOnboarding{}, ErrNotFound
	}
	return value, mapPGError(err)
}

// SaveAccountOnboarding 以单条 SQL 执行 CAS；首次保存冲突及旧 revision 均返回 ErrConflict。
func (r *PostgresRepository) SaveAccountOnboarding(ctx context.Context, value AccountOnboarding, expected uint64) (AccountOnboarding, error) {
	var row pgx.Row
	if expected == 0 {
		row = r.query.QueryRow(ctx, `INSERT INTO account_onboarding(user_id,version,setup_completed,tour_completed,tour_dismissed,revision,updated_at)
VALUES($1,$2,$3,$4,$5,1,$6) ON CONFLICT (user_id) DO NOTHING RETURNING `+onboardingColumns,
			value.UserID, value.Version, value.SetupCompleted, value.TourCompleted, value.TourDismissed, value.UpdatedAt)
	} else {
		row = r.query.QueryRow(ctx, `UPDATE account_onboarding SET version=$2,setup_completed=$3,tour_completed=$4,tour_dismissed=$5,revision=revision+1,updated_at=$6
WHERE user_id=$1 AND revision=$7 RETURNING `+onboardingColumns,
			value.UserID, value.Version, value.SetupCompleted, value.TourCompleted, value.TourDismissed, value.UpdatedAt, expected)
	}
	saved, err := scanOnboarding(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return AccountOnboarding{}, ErrConflict
	}
	return saved, mapPGError(err)
}
