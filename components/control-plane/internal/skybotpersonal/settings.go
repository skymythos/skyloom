package skybotpersonal

import (
	"context"

	"github.com/jackc/pgx/v5"
)

type Settings struct {
	Enabled  bool   `json:"enabled"`
	Revision uint64 `json:"revision"`
}

func (s *Store) PlatformSettings(ctx context.Context) (Settings, error) {
	var settings Settings
	if s == nil || s.pool == nil {
		return settings, ErrUnavailable
	}
	err := s.pool.QueryRow(ctx, `SELECT enabled,revision FROM skybot_personal_settings WHERE singleton=TRUE`).Scan(&settings.Enabled, &settings.Revision)
	return settings, err
}

func lockSettings(ctx context.Context, tx pgx.Tx) (bool, error) {
	var enabled bool
	err := tx.QueryRow(ctx, `SELECT enabled FROM skybot_personal_settings WHERE singleton=TRUE FOR SHARE`).Scan(&enabled)
	return enabled, err
}

func requireEnabled(ctx context.Context, tx pgx.Tx) error {
	enabled, err := lockSettings(ctx, tx)
	if err != nil {
		return err
	}
	if !enabled {
		return ErrUnavailable
	}
	return nil
}

func (s *Store) SavePlatformSettings(ctx context.Context, enabled bool, expectedRevision uint64) (Settings, error) {
	var settings Settings
	if s == nil || s.pool == nil {
		return settings, ErrUnavailable
	}
	err := s.transaction(ctx, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `UPDATE skybot_personal_settings SET enabled=$1,revision=revision+1 WHERE singleton=TRUE AND revision=$2 RETURNING enabled,revision`, enabled, expectedRevision).Scan(&settings.Enabled, &settings.Revision)
		if err != nil {
			return noRows(err, ErrConflict)
		}
		if !enabled {
			if _, err = tx.Exec(ctx, `UPDATE skybot_personal_jobs SET state='finished',prompt='',lease_until=NULL,finished_at=clock_timestamp(),result='{"ok":false,"error":"runner_disabled"}' WHERE state='queued'`); err != nil {
				return err
			}
			_, err = tx.Exec(ctx, `UPDATE skybot_personal_runners SET pairing_hash=NULL,pairing_expires_at=NULL WHERE pairing_hash IS NOT NULL`)
		}
		return err
	})
	return settings, err
}
