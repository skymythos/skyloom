package oidcprovider

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Migrate 创建独立协议状态表；已有身份、会话和用户数据不被修改。
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	_, err := pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS oidc_provider_keys (issuer TEXT PRIMARY KEY, encrypted_key BYTEA NOT NULL);
 CREATE TABLE IF NOT EXISTS oidc_provider_requests (id TEXT PRIMARY KEY, issuer TEXT NOT NULL, payload JSONB NOT NULL, binding TEXT NOT NULL, code_hash TEXT UNIQUE, issued BOOLEAN NOT NULL DEFAULT FALSE, expires_at TIMESTAMPTZ NOT NULL);
 CREATE INDEX IF NOT EXISTS oidc_provider_requests_expiry ON oidc_provider_requests(expires_at);
 CREATE TABLE IF NOT EXISTS oidc_provider_tokens (id TEXT PRIMARY KEY, issuer TEXT NOT NULL, subject TEXT NOT NULL, client_id TEXT NOT NULL, scopes JSONB NOT NULL, expires_at TIMESTAMPTZ NOT NULL);
 CREATE INDEX IF NOT EXISTS oidc_provider_tokens_expiry ON oidc_provider_tokens(expires_at);`)
	return err
}

func randomID() (string, error) {
	data := make([]byte, 32)
	_, err := rand.Read(data)
	return base64.RawURLEncoding.EncodeToString(data), err
}

func digest(value string) string {
	sum := sha256.Sum256([]byte(value))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func signingKey(ctx context.Context, pool *pgxpool.Pool, issuer string, key []byte) (*rsa.PrivateKey, error) {
	existing, err := readKey(ctx, pool, issuer)
	if err == nil {
		return decodeKey(existing, key, issuer)
	}
	if !errors.Is(err, errMissing) {
		return nil, err
	}
	generated, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	encrypted, err := encryptKey(x509.MarshalPKCS1PrivateKey(generated), key, issuer)
	if err != nil {
		return nil, err
	}
	if _, err = pool.Exec(ctx, `INSERT INTO oidc_provider_keys(issuer,encrypted_key) VALUES($1,$2) ON CONFLICT DO NOTHING`, issuer, encrypted); err != nil {
		return nil, err
	}
	existing, err = readKey(ctx, pool, issuer)
	if err != nil {
		return nil, err
	}
	return decodeKey(existing, key, issuer)
}

func readKey(ctx context.Context, pool *pgxpool.Pool, issuer string) ([]byte, error) {
	var value []byte
	err := pool.QueryRow(ctx, `SELECT encrypted_key FROM oidc_provider_keys WHERE issuer=$1`, issuer).Scan(&value)
	return value, missing(err)
}

func keyCipher(key []byte) (cipher.AEAD, error) {
	sum := sha256.Sum256(append([]byte("fusion-oidc-signing-key-v1\x00"), key...))
	block, err := aes.NewCipher(sum[:])
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func encryptKey(plain, key []byte, issuer string) ([]byte, error) {
	box, err := keyCipher(key)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, box.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return nil, err
	}
	return box.Seal(nonce, nonce, plain, []byte(issuer)), nil
}

func decodeKey(encrypted, key []byte, issuer string) (*rsa.PrivateKey, error) {
	box, err := keyCipher(key)
	if err != nil {
		return nil, err
	}
	if len(encrypted) < box.NonceSize() {
		return nil, errors.New("invalid persisted OIDC key")
	}
	plain, err := box.Open(nil, encrypted[:box.NonceSize()], encrypted[box.NonceSize():], []byte(issuer))
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	return x509.ParsePKCS1PrivateKey(plain)
}

// cleanupExpired 每次授权清理最多各 100 条过期事务和 token，限制清理工作量并避免长期累积。
func (s *storage) cleanupExpired(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `WITH old_requests AS (SELECT id FROM oidc_provider_requests WHERE issuer=$1 AND expires_at<now() LIMIT 100), deleted_requests AS (DELETE FROM oidc_provider_requests WHERE id IN (SELECT id FROM old_requests)), old_tokens AS (SELECT id FROM oidc_provider_tokens WHERE issuer=$1 AND expires_at<now() LIMIT 100) DELETE FROM oidc_provider_tokens WHERE id IN (SELECT id FROM old_tokens)`, s.config.Issuer)
	return err
}

func (s *storage) putRequest(ctx context.Context, r *authRequest, binding string) error {
	if err := s.cleanupExpired(ctx); err != nil {
		return err
	}
	payload, err := json.Marshal(r)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO oidc_provider_requests(id,issuer,payload,binding,expires_at) VALUES($1,$2,$3,$4,$5)`, r.ID, s.config.Issuer, payload, binding, time.Now().Add(10*time.Minute))
	return err
}

func (s *storage) requestByID(ctx context.Context, id string) (*authRequest, error) {
	var payload []byte
	err := s.pool.QueryRow(ctx, `SELECT payload FROM oidc_provider_requests WHERE id=$1 AND issuer=$2 AND expires_at>now() AND binding=$3`, id, s.config.Issuer, bindingFrom(ctx)).Scan(&payload)
	if err != nil {
		return nil, missing(err)
	}
	var request authRequest
	if err = json.Unmarshal(payload, &request); err != nil {
		return nil, err
	}
	return &request, nil
}

// consumeCode 原子夺取一次性授权码；并发兑换只有一个成功，失败校验也不恢复旧码。
func (s *storage) consumeCode(ctx context.Context, code string) (*authRequest, error) {
	var payload []byte
	err := s.pool.QueryRow(ctx, `UPDATE oidc_provider_requests SET code_hash=NULL WHERE issuer=$1 AND code_hash=$2 AND expires_at>now() RETURNING payload`, s.config.Issuer, digest(code)).Scan(&payload)
	if err != nil {
		return nil, missing(err)
	}
	var request authRequest
	if err = json.Unmarshal(payload, &request); err != nil {
		return nil, err
	}
	return &request, nil
}

func (s *storage) authorize(ctx context.Context, id, subject string) error {
	request, err := s.requestByID(ctx, id)
	if err != nil {
		return err
	}
	if request.Subject != "" && request.Subject != subject {
		return errors.New("OIDC transaction account changed")
	}
	request.Subject = subject
	browser, _ := ctx.Value(browserContextKey{}).(browserContext)
	request.AuthTime = browser.authTime
	payload, err := json.Marshal(request)
	if err != nil {
		return err
	}
	result, err := s.pool.Exec(ctx, `UPDATE oidc_provider_requests SET payload=$1 WHERE id=$2 AND issuer=$3 AND binding=$4 AND issued=FALSE AND expires_at>now()`, payload, id, s.config.Issuer, bindingFrom(ctx))
	if err == nil && result.RowsAffected() != 1 {
		return errMissing
	}
	return err
}
