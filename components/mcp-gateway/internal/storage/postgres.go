package storage

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Postgres 将连接定义、静态密钥、OAuth 令牌及一次性事务统一加密后写入。
// AAD 同时绑定 key 与 revision，复制其他记录或回放旧密文会解密失败。
type Postgres struct {
	pool   *pgxpool.Pool
	cipher cipher.AEAD
}

func NewPostgres(ctx context.Context, pool *pgxpool.Pool, key []byte) (*Postgres, error) {
	if pool == nil || len(key) != 32 {
		return nil, errors.New("gateway storage requires a pool and 32-byte key")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if err := initializeSchema(ctx, pool); err != nil {
		return nil, fmt.Errorf("initialize gateway storage: %w", err)
	}
	store := &Postgres{pool: pool, cipher: aead}
	if err := store.purgeRemovedBuiltinRecords(ctx); err != nil {
		return nil, fmt.Errorf("purge removed builtin gateway records: %w", err)
	}
	return store, nil
}

// initializeSchema 串行化跨副本首次建表，避免 IF NOT EXISTS 的系统目录竞争。
func initializeSchema(ctx context.Context, pool *pgxpool.Pool) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('fusion.mcp-gateway.storage-init'))`); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS mcp_gateway_records (
record_key text PRIMARY KEY, revision bigint NOT NULL CHECK(revision>0),
ciphertext bytea NOT NULL, updated_at timestamptz NOT NULL DEFAULT now())`)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (p *Postgres) Get(ctx context.Context, key string) (Record, error) {
	var revision uint64
	var encrypted []byte
	err := p.pool.QueryRow(ctx, `SELECT revision,ciphertext FROM mcp_gateway_records WHERE record_key=$1`, key).Scan(&revision, &encrypted)
	if errors.Is(err, pgx.ErrNoRows) {
		return Record{}, ErrNotFound
	}
	if err != nil {
		return Record{}, err
	}
	value, err := p.open(key, revision, encrypted)
	return Record{Version: revision, Value: value}, err
}

func (p *Postgres) Put(ctx context.Context, key string, value json.RawMessage, expected uint64) error {
	if !validRecord(key, value, expected) {
		return errors.New("invalid gateway storage record")
	}
	nonce := make([]byte, p.cipher.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	encrypted := p.cipher.Seal(nonce, nonce, value, recordAAD(key, expected+1))
	if expected == 0 {
		_, err := p.pool.Exec(ctx, `INSERT INTO mcp_gateway_records(record_key,revision,ciphertext) VALUES($1,1,$2)`, key, encrypted)
		var conflict *pgconn.PgError
		if errors.As(err, &conflict) && conflict.Code == "23505" {
			return ErrConflict
		}
		return err
	}
	tag, err := p.pool.Exec(ctx, `UPDATE mcp_gateway_records SET revision=revision+1,ciphertext=$3,updated_at=now() WHERE record_key=$1 AND revision=$2`, key, expected, encrypted)
	if err == nil && tag.RowsAffected() != 1 {
		return ErrConflict
	}
	return err
}

func validRecord(key string, value json.RawMessage, expected uint64) bool {
	return key != "" && len(key) <= 512 && json.Valid(value) && len(value) <= 8<<20 && expected < 1<<63-1
}

func (p *Postgres) open(key string, revision uint64, value []byte) (json.RawMessage, error) {
	size := p.cipher.NonceSize()
	if len(value) < size {
		return nil, errors.New("invalid gateway ciphertext")
	}
	plain, err := p.cipher.Open(nil, value[:size], value[size:], recordAAD(key, revision))
	if err != nil {
		return nil, errors.New("gateway storage decryption failed")
	}
	return plain, nil
}

func recordAAD(key string, version uint64) []byte {
	return []byte(key + "\x00" + strconv.FormatUint(version, 10))
}

var removedBuiltinAssetIDs = map[string]struct{}{
	"9597f447-5234-5fea-8a12-3d9d37e1a473": {}, // skymythos-tasks
	"39ddcae2-2f06-5d16-bc3c-822c13fb0379": {}, // skymythos-knowledge
	"025adb25-63d5-5515-b072-85c21752cf75": {}, // skymythos-projects
}

type gatewayBindingRecord struct {
	key        string
	revision   uint64
	ciphertext []byte
}

func (p *Postgres) purgeRemovedBuiltinRecords(ctx context.Context) error {
	rows, err := p.pool.Query(ctx, `SELECT record_key, revision, ciphertext FROM mcp_gateway_records WHERE record_key LIKE 'binding:%'`)
	if err != nil {
		return err
	}
	var candidates []gatewayBindingRecord
	for rows.Next() {
		var item gatewayBindingRecord
		if scanErr := rows.Scan(&item.key, &item.revision, &item.ciphertext); scanErr != nil {
			rows.Close()
			return scanErr
		}
		if p.shouldPurgeBinding(item) {
			candidates = append(candidates, item)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, item := range candidates {
		if _, err := p.pool.Exec(ctx, `DELETE FROM mcp_gateway_records WHERE record_key = $1 AND revision = $2`, item.key, item.revision); err != nil {
			return err
		}
	}
	return nil
}

func (p *Postgres) shouldPurgeBinding(item gatewayBindingRecord) bool {
	plain, err := p.open(item.key, item.revision, item.ciphertext)
	if err != nil {
		return false
	}
	var doc struct {
		Binding struct {
			AssetID string `json:"assetId"`
		} `json:"binding"`
	}
	if json.Unmarshal(plain, &doc) != nil {
		return false
	}
	_, removed := removedBuiltinAssetIDs[doc.Binding.AssetID]
	return removed
}
