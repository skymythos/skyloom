package e2bpool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Cipher encrypts and authenticates serialized E2B sandbox access tokens using AEAD.
type Cipher interface {
	Version() string
	Wrap(ctx context.Context, plaintext, aad []byte) (string, error)
	Unwrap(ctx context.Context, version, encoded string, aad []byte) ([]byte, error)
}

// TokenStore persists E2B sandbox access tokens across control-plane restarts.
type TokenStore interface {
	SaveToken(ctx context.Context, clusterID string, sb e2bclient.Sandbox) error
	LoadToken(ctx context.Context, clusterID, sandboxID string) (e2bclient.Sandbox, bool, error)
	DeleteToken(ctx context.Context, clusterID, sandboxID string) error
}

type sandboxTokenPayload struct {
	EnvdAccessToken    string `json:"envd_access_token,omitempty"`
	TrafficAccessToken string `json:"traffic_access_token,omitempty"`
}

// PostgresTokenStore stores AEAD-encrypted sandbox tokens in PostgreSQL e2b_sandbox_tokens.
type PostgresTokenStore struct {
	query  pgQuerier
	cipher Cipher
}

// NewPostgresTokenStore constructs a PostgreSQL-backed AEAD TokenStore.
func NewPostgresTokenStore(pool *pgxpool.Pool, cipher Cipher) (*PostgresTokenStore, error) {
	if cipher == nil {
		return nil, fmt.Errorf("%w: AEAD cipher is required", ErrInvalidConfig)
	}
	return &PostgresTokenStore{query: pool, cipher: cipher}, nil
}

// Migrate applies e2bpool database migrations including e2b_sandbox_tokens.
func (s *PostgresTokenStore) Migrate(ctx context.Context) error {
	return runE2BPoolMigrations(ctx, s.query)
}

// SaveToken encrypts sandbox envd/traffic access tokens and upserts them by (clusterID, sandboxID).
func (s *PostgresTokenStore) SaveToken(ctx context.Context, clusterID string, sb e2bclient.Sandbox) error {
	cID := strings.TrimSpace(clusterID)
	sID := strings.TrimSpace(sb.SandboxID)
	if cID == "" || sID == "" {
		return fmt.Errorf("%w: clusterID and sandboxID are required", ErrInvalidConfig)
	}
	raw, err := json.Marshal(sandboxTokenPayload{
		EnvdAccessToken:    sb.EnvdAccessToken,
		TrafficAccessToken: sb.TrafficAccessToken,
	})
	if err != nil {
		return err
	}
	ciphertext, err := s.cipher.Wrap(ctx, raw, tokenAAD(cID, sID))
	if err != nil {
		return err
	}
	const stmt = `
INSERT INTO e2b_sandbox_tokens (cluster_id, sandbox_id, key_version, ciphertext, domain, updated_at)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (cluster_id, sandbox_id)
DO UPDATE SET key_version = EXCLUDED.key_version,
              ciphertext = EXCLUDED.ciphertext,
              domain = EXCLUDED.domain,
              updated_at = EXCLUDED.updated_at`
	_, err = s.query.Exec(ctx, stmt, cID, sID, s.cipher.Version(), ciphertext, strings.TrimSpace(sb.Domain), time.Now().UTC())
	return err
}

// LoadToken fetches and decrypts persisted sandbox access tokens for (clusterID, sandboxID).
func (s *PostgresTokenStore) LoadToken(ctx context.Context, clusterID, sandboxID string) (e2bclient.Sandbox, bool, error) {
	cID := strings.TrimSpace(clusterID)
	sID := strings.TrimSpace(sandboxID)
	if cID == "" || sID == "" {
		return e2bclient.Sandbox{}, false, nil
	}
	const stmt = `
SELECT key_version, ciphertext, domain
FROM e2b_sandbox_tokens
WHERE cluster_id = $1 AND sandbox_id = $2`
	var version, ciphertext, domain string
	err := s.query.QueryRow(ctx, stmt, cID, sID).Scan(&version, &ciphertext, &domain)
	if errors.Is(err, pgx.ErrNoRows) {
		return e2bclient.Sandbox{}, false, nil
	}
	if err != nil {
		return e2bclient.Sandbox{}, false, err
	}
	plaintext, err := s.cipher.Unwrap(ctx, version, ciphertext, tokenAAD(cID, sID))
	if err != nil {
		return e2bclient.Sandbox{}, false, err
	}
	var payload sandboxTokenPayload
	if err := json.Unmarshal(plaintext, &payload); err != nil {
		return e2bclient.Sandbox{}, false, err
	}
	return e2bclient.Sandbox{
		SandboxID:          sID,
		Domain:             domain,
		EnvdAccessToken:    payload.EnvdAccessToken,
		TrafficAccessToken: payload.TrafficAccessToken,
	}, true, nil
}

// DeleteToken removes persisted access tokens once a sandbox is torn down.
func (s *PostgresTokenStore) DeleteToken(ctx context.Context, clusterID, sandboxID string) error {
	cID := strings.TrimSpace(clusterID)
	sID := strings.TrimSpace(sandboxID)
	if cID == "" || sID == "" {
		return nil
	}
	const stmt = `DELETE FROM e2b_sandbox_tokens WHERE cluster_id = $1 AND sandbox_id = $2`
	_, err := s.query.Exec(ctx, stmt, cID, sID)
	return err
}

// DeleteStaleTokens removes expired sandbox token ciphertexts older than updatedBefore.
func (s *PostgresTokenStore) DeleteStaleTokens(ctx context.Context, updatedBefore time.Time) error {
	const stmt = `DELETE FROM e2b_sandbox_tokens WHERE updated_at < $1`
	_, err := s.query.Exec(ctx, stmt, updatedBefore.UTC())
	return err
}

func tokenAAD(clusterID, sandboxID string) []byte {
	return []byte(clusterID + "\x00" + sandboxID)
}
