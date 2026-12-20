package notificationconnection

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresStore struct{ Pool *pgxpool.Pool }

func (s PostgresStore) Migrate(ctx context.Context) error {
	_, err := s.Pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS notification_connections (
 id text PRIMARY KEY, revision bigint NOT NULL);
CREATE TABLE IF NOT EXISTS notification_connection_revisions (
 id text NOT NULL REFERENCES notification_connections(id), revision bigint NOT NULL,
 body jsonb NOT NULL, ciphertext text NOT NULL, key_version text NOT NULL,
 PRIMARY KEY(id,revision));`)
	return err
}

func (s PostgresStore) Get(ctx context.Context, id string, revision uint64) (Record, error) {
	return ReadVersion(ctx, s.Pool, id, revision)
}

// ReadVersion 在调用方的事务或连接中读取不可变版本，避免持锁时再次等待连接池。
func ReadVersion(ctx context.Context, query interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, id string, revision uint64) (Record, error) {
	row := query.QueryRow(ctx, `SELECT r.body,r.ciphertext,r.key_version FROM notification_connection_revisions r
 JOIN notification_connections h USING(id) WHERE r.id=$1 AND r.revision=CASE WHEN $2::bigint=0 THEN h.revision ELSE $2 END`, id, revision)
	return scan(row)
}

func (s PostgresStore) List(ctx context.Context) ([]Record, error) {
	rows, err := s.Pool.Query(ctx, `SELECT r.body,r.ciphertext,r.key_version FROM notification_connection_revisions r
 JOIN notification_connections h ON h.id=r.id AND h.revision=r.revision ORDER BY r.body->>'name',r.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Record{}
	for rows.Next() {
		record, err := scan(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, record)
	}
	return result, rows.Err()
}

func (s PostgresStore) Save(ctx context.Context, record Record, expected uint64) (Record, error) {
	body, err := json.Marshal(record.Connection)
	if err != nil {
		return Record{}, err
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return Record{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	query := `INSERT INTO notification_connections(id,revision) VALUES($1,$2) ON CONFLICT DO NOTHING`
	arguments := []any{record.ID, record.Revision}
	if expected > 0 {
		query = `UPDATE notification_connections SET revision=$2 WHERE id=$1 AND revision=$3`
		arguments = append(arguments, expected)
	}
	tag, err := tx.Exec(ctx, query, arguments...)
	if err != nil {
		return Record{}, err
	}
	if tag.RowsAffected() != 1 {
		return Record{}, ErrConflict
	}
	_, err = tx.Exec(ctx, `INSERT INTO notification_connection_revisions(id,revision,body,ciphertext,key_version) VALUES($1,$2,$3,$4,$5)`, record.ID, record.Revision, body, record.Ciphertext, record.KeyVersion)
	if err != nil {
		return Record{}, err
	}
	return record, tx.Commit(ctx)
}

func scan(row interface{ Scan(...any) error }) (Record, error) {
	var record Record
	var body []byte
	err := row.Scan(&body, &record.Ciphertext, &record.KeyVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return Record{}, ErrNotFound
	}
	if err != nil {
		return Record{}, err
	}
	err = json.Unmarshal(body, &record.Connection)
	return record, err
}
