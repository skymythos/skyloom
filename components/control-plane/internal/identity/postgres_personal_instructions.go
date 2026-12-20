package identity

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

func (r *PostgresRepository) GetPersonalInstructions(ctx context.Context, userID string) (PersonalInstructions, error) {
	var value PersonalInstructions
	err := r.query.QueryRow(ctx, `SELECT user_id::text,text,enabled,revision,updated_at FROM personal_instructions WHERE user_id=$1`, userID).
		Scan(&value.UserID, &value.Text, &value.Enabled, &value.Revision, &value.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return PersonalInstructions{}, ErrNotFound
	}
	return value, mapPGError(err)
}

// SavePersonalInstructions 锁定用户行并在同一事务内 CAS 当前快照、追加历史。
// active 用户 expected=0 且无旧快照时生成 revision=1；版本不符返回 ErrConflict，两个表均不变。
func (r *PostgresRepository) SavePersonalInstructions(ctx context.Context, value PersonalInstructions, expected uint64) (PersonalInstructions, error) {
	if r.pool == nil {
		return savePersonalInstructionsPostgres(ctx, r.query, value, expected)
	}
	// READ COMMITTED 配合用户行锁串行化同一用户的保存和停用；
	// 随后执行的 CAS 会看到前一次提交的 revision 并稳定返回 ErrConflict。
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return PersonalInstructions{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	saved, err := savePersonalInstructionsPostgres(ctx, tx, value, expected)
	if err != nil {
		return PersonalInstructions{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return PersonalInstructions{}, mapPGError(err)
	}
	return saved, nil
}

func savePersonalInstructionsPostgres(ctx context.Context, query pgQuerier, value PersonalInstructions, expected uint64) (PersonalInstructions, error) {
	var status UserStatus
	var kind UserKind
	err := query.QueryRow(ctx, `SELECT status,kind FROM users WHERE id=$1 FOR UPDATE`, value.UserID).Scan(&status, &kind)
	if errors.Is(err, pgx.ErrNoRows) {
		return PersonalInstructions{}, ErrNotFound
	}
	if err != nil {
		return PersonalInstructions{}, mapPGError(err)
	}
	if status != UserActive || kind == UserKindService {
		return PersonalInstructions{}, ErrForbidden
	}
	if expected == 0 {
		err = query.QueryRow(ctx, `INSERT INTO personal_instructions(user_id,text,enabled,revision,updated_at)
VALUES($1,$2,$3,1,$4) ON CONFLICT (user_id) DO NOTHING
RETURNING user_id::text,text,enabled,revision,updated_at`, value.UserID, value.Text, value.Enabled, value.UpdatedAt).
			Scan(&value.UserID, &value.Text, &value.Enabled, &value.Revision, &value.UpdatedAt)
	} else {
		err = query.QueryRow(ctx, `UPDATE personal_instructions SET text=$2,enabled=$3,revision=revision+1,updated_at=$4
WHERE user_id=$1 AND revision=$5 RETURNING user_id::text,text,enabled,revision,updated_at`,
			value.UserID, value.Text, value.Enabled, value.UpdatedAt, expected).
			Scan(&value.UserID, &value.Text, &value.Enabled, &value.Revision, &value.UpdatedAt)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return PersonalInstructions{}, ErrConflict
	}
	if err != nil {
		return PersonalInstructions{}, mapPGError(err)
	}
	_, err = query.Exec(ctx, `INSERT INTO personal_instruction_versions(user_id,revision,text,enabled,updated_at) VALUES($1,$2,$3,$4,$5)`,
		value.UserID, value.Revision, value.Text, value.Enabled, value.UpdatedAt)
	if err != nil {
		return PersonalInstructions{}, mapPGError(err)
	}
	return value, nil
}

func (r *PostgresRepository) ListPersonalInstructionVersions(ctx context.Context, userID string) ([]PersonalInstructions, error) {
	rows, err := r.query.Query(ctx, `SELECT user_id::text,text,enabled,revision,updated_at FROM personal_instruction_versions
WHERE user_id=$1 ORDER BY revision DESC LIMIT $2`, userID, PersonalInstructionHistoryLimit)
	if err != nil {
		return nil, mapPGError(err)
	}
	defer rows.Close()
	values := []PersonalInstructions{}
	for rows.Next() {
		var value PersonalInstructions
		if err := rows.Scan(&value.UserID, &value.Text, &value.Enabled, &value.Revision, &value.UpdatedAt); err != nil {
			return nil, mapPGError(err)
		}
		values = append(values, value)
	}
	return values, rows.Err()
}
