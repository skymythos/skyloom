package skybotpersonal

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

type deviceState struct {
	owner       string
	id          string
	online      bool
	connected   bool
	models      []Model
	publicError string
}

const stateColumns = `owner_id, COALESCE(device_id, ''), COALESCE(seen_at > clock_timestamp() - interval '30 seconds', FALSE), connected, models, public_error`

func scanState(row pgx.Row) (deviceState, error) {
	var state deviceState
	err := row.Scan(&state.owner, &state.id, &state.online, &state.connected, &state.models, &state.publicError)
	return state, err
}

func lockOwner(ctx context.Context, tx pgx.Tx, owner string) (deviceState, error) {
	state, err := scanState(tx.QueryRow(ctx, `SELECT `+stateColumns+` FROM skybot_personal_runners WHERE owner_id=$1 FOR UPDATE`, owner))
	return state, noRows(err, ErrUnavailable)
}

func lockDevice(ctx context.Context, tx pgx.Tx, token string) (deviceState, error) {
	if len(token) != 43 {
		return deviceState{}, ErrUnauthorized
	}
	state, err := scanState(tx.QueryRow(ctx, `SELECT `+stateColumns+` FROM skybot_personal_runners WHERE token_hash=$1 FOR UPDATE`, secretHash(token)))
	return state, noRows(err, ErrUnauthorized)
}

// CreatePairing 替换同一用户未使用的短期配对码。
func (s *Store) CreatePairing(ctx context.Context, owner string) (Pairing, error) {
	if s.retired {
		return Pairing{}, ErrRetired
	}
	if owner == "" {
		return Pairing{}, ErrUnauthorized
	}
	code := randomSecret(16)
	var expires time.Time
	err := s.transaction(ctx, func(tx pgx.Tx) error {
		if err := requireEnabled(ctx, tx); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `
		INSERT INTO skybot_personal_runners(owner_id,pairing_hash,pairing_expires_at)
		VALUES ($1,$2,clock_timestamp()+$3::interval)
		ON CONFLICT (owner_id) DO UPDATE SET pairing_hash=EXCLUDED.pairing_hash,
			pairing_expires_at=EXCLUDED.pairing_expires_at
		WHERE skybot_personal_runners.device_id IS NULL
		RETURNING pairing_expires_at`, owner, secretHash(code), pairLifetime).Scan(&expires)
	})
	if err != nil {
		return Pairing{}, noRows(err, ErrConflict)
	}
	return Pairing{Code: code, ExpiresAt: expires}, nil
}

// Pair 原子消费配对码并签发当前设备的本地凭据。
func (s *Store) Pair(ctx context.Context, code string) (Device, error) {
	if s.retired {
		return Device{}, ErrRetired
	}
	if len(code) != 22 {
		return Device{}, ErrUnauthorized
	}
	device := Device{DeviceID: randomSecret(16), Token: randomSecret(32)}
	var id string
	err := s.transaction(ctx, func(tx pgx.Tx) error {
		if err := requireEnabled(ctx, tx); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `
		UPDATE skybot_personal_runners SET device_id=$2,token_hash=$3,
			pairing_hash=NULL,pairing_expires_at=NULL,seen_at=NULL
		WHERE pairing_hash=$1 AND device_id IS NULL AND pairing_expires_at>clock_timestamp()
		RETURNING device_id`, secretHash(code), device.DeviceID, secretHash(device.Token)).Scan(&id)
	})
	if err != nil {
		return Device{}, noRows(err, ErrUnauthorized)
	}
	return device, nil
}

// Status 返回本人当前 Runner 的状态及公开的模型目录。
func (s *Store) Status(ctx context.Context, owner string) (Status, error) {
	st := Status{Models: []Model{}}
	err := s.transaction(ctx, func(tx pgx.Tx) error {
		enabled, err := lockSettings(ctx, tx)
		if err != nil {
			return err
		}
		st.Enabled = enabled
		if !enabled {
			return nil
		}
		var id sql.NullString
		err = tx.QueryRow(ctx, `
        SELECT r.device_id, COALESCE(r.seen_at>clock_timestamp()-$2::interval,FALSE), r.connected, r.models, r.public_error,
            EXISTS (SELECT 1 FROM skybot_personal_jobs j WHERE j.owner_id=r.owner_id AND j.device_id=r.device_id
                AND j.kind<>'inference' AND ((j.state='queued' AND j.queued_until>clock_timestamp())
                OR (j.state IN ('running','canceling') AND j.lease_until>clock_timestamp()))), r.resources
        FROM skybot_personal_runners r WHERE r.owner_id=$1`, owner, presenceLifetime).Scan(&id, &st.Online, &st.Connected, &st.Models, &st.Error, &st.Pending, &st.Resources)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		st.Paired = id.Valid
		return err
	})
	return st, err
}

// Unpair 立即使旧设备凭据、投影和未交付指令失效。
func (s *Store) Unpair(ctx context.Context, owner string) error {
	return s.transaction(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			UPDATE skybot_personal_runners SET device_id=NULL,token_hash=NULL,pairing_hash=NULL,
				pairing_expires_at=NULL,seen_at=NULL,connected=FALSE,models='[]',resources='[]',public_error=''
			WHERE owner_id=$1`, owner); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `WITH removed AS (
			DELETE FROM skybot_personal_jobs WHERE owner_id=$1 AND idempotency_key NOT LIKE 'canonical:%'
		)
		UPDATE skybot_personal_jobs SET state='finished',prompt='',lease_until=NULL,
			finished_at=clock_timestamp(),result='{"ok":false,"error":"device_unpaired"}'
		WHERE owner_id=$1 AND idempotency_key LIKE 'canonical:%'`, owner)
		return err
	})
}

func touchDevice(ctx context.Context, tx pgx.Tx, state deviceState) error {
	_, err := tx.Exec(ctx, `UPDATE skybot_personal_runners SET seen_at=clock_timestamp() WHERE owner_id=$1`, state.owner)
	return err
}
