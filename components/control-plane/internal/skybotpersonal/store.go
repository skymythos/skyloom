package skybotpersonal

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"errors"
	"time"

	resource "github.com/SkyMythos-ai/fusion-harness/contracts/skybotpersonal/v1"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	UsageChat          = "skybot-chat"
	UsageTask          = "skybot-task"
	RuntimePi          = "pi"
	RuntimeCodex       = "codex"
	RuntimeClaude      = "claude"
	RuntimeQwen        = "qwen"
	RuntimeDeepSeek    = "deepseek"
	KindConnect        = "connect"
	KindDisconnect     = "disconnect"
	KindRefresh        = "refresh"
	KindInference      = "inference"
	pairLifetime       = 5 * time.Minute
	presenceLifetime   = 30 * time.Second
	pendingLifetime    = 45 * time.Second
	canonicalKeyPrefix = "canonical:"
)

var (
	ErrUnauthorized = errors.New("invalid personal runner credential")
	ErrUnavailable  = errors.New("personal runner is not ready")
	ErrRetired      = errors.New("local subscription execution has been retired")
	ErrInvalid      = errors.New("invalid personal runner request")
	ErrNotFound     = errors.New("personal runner operation was not found")
	ErrConflict     = errors.New("personal runner operation conflicts with current state")
)

//go:embed migrations/001_personal_runner.sql
var personalRunnerSchema string

//go:embed migrations/002_personal_resources.sql
var personalResourcesSchema string

// Store 持有个人 Runner 的设备、连接投影与命令队列。
type Store struct {
	pool    *pgxpool.Pool
	retired bool
}

func NewStore(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

// OpenRetiredStore 保留存量执行的回执和解绑入口，拒绝新配对与本机执行请求。
func OpenRetiredStore(pool *pgxpool.Pool) *Store {
	store := NewStore(pool)
	store.retired = true
	return store
}

func (s *Store) Migrate(ctx context.Context, legacyEnabled ...bool) error {
	if s == nil || s.pool == nil {
		return ErrUnavailable
	}
	return s.transaction(ctx, func(tx pgx.Tx) error {
		// 多个控制面进程可能在同一套数据库中同时启动。
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('fusion.skybot_personal_runner_schema', 0))`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, personalRunnerSchema); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, personalResourcesSchema); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS skybot_personal_settings (singleton BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (singleton), enabled BOOLEAN NOT NULL DEFAULT FALSE, revision BIGINT NOT NULL DEFAULT 0)`); err != nil {
			return err
		}
		enabled := len(legacyEnabled) > 0 && legacyEnabled[0]
		_, err := tx.Exec(ctx, `INSERT INTO skybot_personal_settings(singleton,enabled) VALUES(TRUE,$1) ON CONFLICT DO NOTHING`, enabled)
		return err
	})
}

type Pairing struct {
	Code      string    `json:"code"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type Device struct {
	DeviceID string `json:"deviceId"`
	Token    string `json:"token"`
}

type Model = resource.Model

type Status struct {
	Enabled   bool                `json:"enabled"`
	Paired    bool                `json:"paired"`
	Online    bool                `json:"online"`
	Connected bool                `json:"connected"`
	Pending   bool                `json:"pending"`
	Models    []Model             `json:"models"`
	Resources []resource.Resource `json:"resources,omitempty"`
	Error     string              `json:"error,omitempty"`
}

type Job struct {
	OwnerID     string `json:"-"`
	WorkspaceID string `json:"-"`
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Usage       string `json:"usage,omitempty"`
	Runtime     string `json:"runtime,omitempty"`
	Model       string `json:"model,omitempty"`
	Prompt      string `json:"prompt,omitempty"`
}

type Inference struct {
	WorkspaceID    string `json:"workspaceId"`
	IdempotencyKey string `json:"idempotencyKey"`
	Usage          string `json:"usage"`
	Runtime        string `json:"runtime"`
	Model          string `json:"model"`
	Prompt         string `json:"prompt"`
	canonical      bool
}

type Completion struct {
	OK        bool                `json:"ok"`
	Reply     string              `json:"reply,omitempty"`
	Error     string              `json:"error,omitempty"`
	Connected bool                `json:"connected,omitempty"`
	Models    []Model             `json:"models,omitempty"`
	Resources []resource.Resource `json:"resources,omitempty"`
}

func randomSecret(size int) string {
	data := make([]byte, size)
	rand.Read(data)
	return base64.RawURLEncoding.EncodeToString(data)
}

func secretHash(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

func noRows(err, mapped error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return mapped
	}
	return err
}

func (s *Store) transaction(ctx context.Context, operation func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, s.pool, operation)
}
