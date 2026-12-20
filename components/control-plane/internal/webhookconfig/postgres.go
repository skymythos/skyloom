// Package webhookconfig 管理平台持久化的 Console 与 Webhook 公网地址。
package webhookconfig

import (
	"context"
	"errors"
	"math"
	"net/url"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrInvalid     = errors.New("invalid webhook public base URL")
	ErrConflict    = errors.New("webhook configuration revision conflict")
	ErrUnavailable = errors.New("webhook configuration unavailable")
)

// Config 是平台共享的非密配置；Revision=0 表示尚未保存，空地址表示暂未填写公网地址。
type Config struct {
	PublicBaseURL        string `json:"publicBaseUrl"`
	ConsolePublicBaseURL string `json:"consolePublicBaseUrl"`
	Revision             uint64 `json:"revision"`
}

// PostgresRepository 每次读取数据库，地址修改在所有实例的下一次请求生效。
type PostgresRepository struct{ pool *pgxpool.Pool }

// NewPostgresRepository 复用平台数据库，不依赖部署环境中的公网域名。
func NewPostgresRepository(pool *pgxpool.Pool) *PostgresRepository {
	return &PostgresRepository{pool: pool}
}

// Migrate 创建单例表；重复执行保留已保存配置。
func (r *PostgresRepository) Migrate(ctx context.Context) error {
	if r == nil || r.pool == nil {
		return ErrUnavailable
	}
	_, err := r.pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS platform_webhook_config (
		singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
		public_base_url text NOT NULL, console_public_base_url text,
		revision bigint NOT NULL CHECK(revision > 0));
		ALTER TABLE platform_webhook_config ADD COLUMN IF NOT EXISTS console_public_base_url text`)
	return err
}

// Get 未配置时返回空地址和零版本；数据库读取失败原样返回错误。
func (r *PostgresRepository) Get(ctx context.Context) (Config, error) {
	if r == nil || r.pool == nil {
		return Config{}, ErrUnavailable
	}
	var value Config
	err := r.pool.QueryRow(ctx, `SELECT public_base_url,COALESCE(console_public_base_url,''),revision FROM platform_webhook_config WHERE singleton=true`).Scan(&value.PublicBaseURL, &value.ConsolePublicBaseURL, &value.Revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return value, nil
	}
	return value, err
}

// PublicBaseURL 为回调地址消费者提供当前地址；空地址合法，读取失败不能退回旧值。
func (r *PostgresRepository) PublicBaseURL(ctx context.Context) (string, error) {
	value, err := r.Get(ctx)
	return value.PublicBaseURL, err
}

// ConsolePublicBaseURL 为登录回调与 Console 链接提供管理平台当前公网地址。
func (r *PostgresRepository) ConsolePublicBaseURL(ctx context.Context) (string, error) {
	value, err := r.Get(ctx)
	return value.ConsolePublicBaseURL, err
}

// Save 使用同一版本原子保存两类地址，任一非法地址均不会产生部分写入。
func (r *PostgresRepository) Save(ctx context.Context, address, consoleAddress string, expected uint64) (Config, error) {
	address, err := canonicalURL(address)
	if err != nil || expected >= math.MaxInt64 {
		return Config{}, ErrInvalid
	}
	consoleAddress, err = canonicalURL(consoleAddress)
	if err != nil {
		return Config{}, ErrInvalid
	}
	if r == nil || r.pool == nil {
		return Config{}, ErrUnavailable
	}
	value := Config{PublicBaseURL: address, ConsolePublicBaseURL: consoleAddress}
	if expected == 0 {
		err = r.pool.QueryRow(ctx, `INSERT INTO platform_webhook_config(singleton,public_base_url,console_public_base_url,revision)
			VALUES(true,$1,$2,1) ON CONFLICT DO NOTHING RETURNING revision`, address, consoleAddress).Scan(&value.Revision)
	} else {
		err = r.pool.QueryRow(ctx, `UPDATE platform_webhook_config SET public_base_url=$1,console_public_base_url=$2,revision=revision+1
			WHERE singleton=true AND revision=$3 RETURNING revision`, address, consoleAddress, expected).Scan(&value.Revision)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return Config{}, ErrConflict
	}
	return value, err
}

func canonicalURL(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", nil
	}
	parsed, err := url.Parse(value)
	if err != nil || len(value) > 2048 {
		return "", ErrInvalid
	}
	if !validOriginAuthority(parsed) || !validOriginLocation(parsed, value) {
		return "", ErrInvalid
	}
	parsed.Path = ""
	return parsed.String(), nil
}

func validOriginAuthority(parsed *url.URL) bool {
	return (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Hostname() != "" && parsed.User == nil
}

func validOriginLocation(parsed *url.URL, raw string) bool {
	return (parsed.Path == "" || parsed.Path == "/") && parsed.RawPath == "" &&
		parsed.RawQuery == "" && !parsed.ForceQuery && parsed.Fragment == "" && !strings.Contains(raw, "#")
}
