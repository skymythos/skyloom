package idempotency

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresStore struct{ pool *pgxpool.Pool }

func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore { return &PostgresStore{pool: pool} }

func (store *PostgresStore) Migrate(ctx context.Context) error {
	if store == nil || store.pool == nil {
		return errors.New("idempotency PostgreSQL pool is required")
	}
	_, err := store.pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS http_idempotency_records (
actor_id text NOT NULL,
operation_id text NOT NULL,
idempotency_key text NOT NULL,
request_sha256 text NOT NULL,
state text NOT NULL CHECK (state IN ('in_progress','completed')),
response_status integer,
response_content_type text,
response_body bytea,
created_at timestamptz NOT NULL DEFAULT now(),
updated_at timestamptz NOT NULL DEFAULT now(),
PRIMARY KEY (actor_id, operation_id, idempotency_key)
)`)
	if err != nil {
		return fmt.Errorf("migrate HTTP idempotency records: %w", err)
	}
	return nil
}

func (store *PostgresStore) Begin(ctx context.Context, identity Identity, digest string) (*Replay, error) {
	if store == nil || store.pool == nil {
		return nil, errors.New("idempotency store is unavailable")
	}
	tx, err := store.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	command, err := tx.Exec(ctx, `INSERT INTO http_idempotency_records
(actor_id,operation_id,idempotency_key,request_sha256,state)
VALUES($1,$2,$3,$4,'in_progress') ON CONFLICT DO NOTHING`, identity.ActorID, identity.OperationID, identity.Key, digest)
	if err != nil {
		return nil, err
	}
	if command.RowsAffected() == 1 {
		if err = tx.Commit(ctx); err != nil {
			return nil, err
		}
		return nil, nil
	}
	var storedDigest, state string
	var status *int
	var contentType *string
	var body []byte
	err = tx.QueryRow(ctx, `SELECT request_sha256,state,response_status,response_content_type,response_body
FROM http_idempotency_records WHERE actor_id=$1 AND operation_id=$2 AND idempotency_key=$3 FOR UPDATE`, identity.ActorID, identity.OperationID, identity.Key).
		Scan(&storedDigest, &state, &status, &contentType, &body)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrInProgress
		}
		return nil, err
	}
	if storedDigest != digest {
		return nil, ErrConflict
	}
	if state != "completed" || status == nil {
		return nil, ErrInProgress
	}
	if retryProjectPurge(identity, *status) {
		return nil, restartProjectPurge(ctx, tx, identity)
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	value := "application/json"
	if contentType != nil {
		value = *contentType
	}
	return &Replay{Status: *status, ContentType: value, Body: body}, nil
}

func restartProjectPurge(ctx context.Context, tx pgx.Tx, identity Identity) error {
	_, err := tx.Exec(ctx, `UPDATE http_idempotency_records
SET state='in_progress',response_status=NULL,response_content_type=NULL,response_body=NULL,updated_at=now()
WHERE actor_id=$1 AND operation_id=$2 AND idempotency_key=$3`, identity.ActorID, identity.OperationID, identity.Key)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (store *PostgresStore) Complete(ctx context.Context, identity Identity, digest string, replay Replay) error {
	if store == nil || store.pool == nil {
		return errors.New("idempotency store is unavailable")
	}
	command, err := store.pool.Exec(ctx, `UPDATE http_idempotency_records
SET state='completed',response_status=$5,response_content_type=$6,response_body=$7,updated_at=now()
WHERE actor_id=$1 AND operation_id=$2 AND idempotency_key=$3 AND request_sha256=$4 AND state='in_progress'`,
		identity.ActorID, identity.OperationID, identity.Key, digest, replay.Status, replay.ContentType, replay.Body)
	if err != nil {
		return err
	}
	if command.RowsAffected() != 1 {
		return ErrConflict
	}
	return nil
}
