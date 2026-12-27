package identity

import (
	"context"
	"errors"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"log/slog"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	defaultPGMaxConnLifetime          = 30 * time.Minute
	defaultPGMaxConnIdleTime          = 5 * time.Minute
	defaultPGHealthCheckPeriod        = time.Minute
	defaultPGStatementTimeoutMS       = "60000"
	defaultPGIdleInTxTimeoutMS        = "60000"
	minConfiguredPGMaxConns     int32 = 4
	maxConfiguredPGMaxConns           = 1024
)

func lookupEnvInt(lookup func(string) (string, bool), key string) (int, bool) {
	if lookup == nil {
		return 0, false
	}
	raw, ok := lookup(key)
	if !ok || strings.TrimSpace(raw) == "" {
		return 0, false
	}
	val, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return 0, false
	}
	return val, true
}

func defaultPGMaxConns() int32 {
	cpus := min(max(runtime.NumCPU(), 1), 256)
	return max(int32(16), int32(cpus)*4) // #nosec G115 -- cpus 已限制在 [1, 256]。
}

func resolvePGMaxConns(databaseURL string, lookup func(string) (string, bool)) int32 {
	if n, ok := lookupEnvInt(lookup, "FUSION_PG_MAX_CONNS"); ok {
		bounded := min(max(n, int(minConfiguredPGMaxConns)), maxConfiguredPGMaxConns)
		return int32(bounded) // #nosec G115 -- bounded 已限制在 [4, 1024]。
	}
	if strings.Contains(databaseURL, "pool_max_conns=") {
		return 0
	}
	return defaultPGMaxConns()
}

func applyPGTimeouts(params map[string]string, lookup func(string) (string, bool)) {
	if _, exists := params["idle_in_transaction_session_timeout"]; !exists {
		params["idle_in_transaction_session_timeout"] = defaultPGIdleInTxTimeoutMS
	}
	if _, exists := params["statement_timeout"]; exists {
		return
	}
	timeout := defaultPGStatementTimeoutMS
	if ms, ok := lookupEnvInt(lookup, "FUSION_PG_STATEMENT_TIMEOUT_MS"); ok && ms >= 0 {
		if ms == 0 {
			return
		}
		timeout = strconv.Itoa(ms)
	}
	params["statement_timeout"] = timeout
}

func applyPGPoolLifecycle(cfg *pgxpool.Config, databaseURL string) {
	if cfg.MinConns == 0 && !strings.Contains(databaseURL, "pool_min_conns=") {
		cfg.MinConns = min(int32(2), cfg.MaxConns)
	}
	if !strings.Contains(databaseURL, "pool_max_conn_lifetime=") {
		cfg.MaxConnLifetime = defaultPGMaxConnLifetime
	}
	if !strings.Contains(databaseURL, "pool_max_conn_idle_time=") {
		cfg.MaxConnIdleTime = defaultPGMaxConnIdleTime
	}
	if !strings.Contains(databaseURL, "pool_health_check_period=") {
		cfg.HealthCheckPeriod = defaultPGHealthCheckPeriod
	}
}

func parsePostgresPoolConfig(databaseURL string, lookup func(string) (string, bool)) (*pgxpool.Config, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, err
	}
	if maxConns := resolvePGMaxConns(databaseURL, lookup); maxConns > 0 {
		cfg.MaxConns = maxConns
	}
	applyPGPoolLifecycle(cfg, databaseURL)
	if cfg.ConnConfig.RuntimeParams == nil {
		cfg.ConnConfig.RuntimeParams = map[string]string{}
	}
	applyPGTimeouts(cfg.ConnConfig.RuntimeParams, lookup)
	cfg.ConnConfig.Tracer = newPostgresQueryTracer(lookup)
	return cfg, nil
}

func openConfiguredPool(ctx context.Context, databaseURL string) (*pgxpool.Pool, error) {
	cfg, err := parsePostgresPoolConfig(databaseURL, os.LookupEnv)
	if err != nil {
		return nil, err
	}
	return pgxpool.NewWithConfig(ctx, cfg)
}

type querySpanKey struct{}

type querySpan struct {
	sql   string
	start time.Time
}

type slowQueryTracer struct {
	threshold time.Duration
	now       func() time.Time
	logger    *slog.Logger
}

func newPostgresQueryTracer(lookup func(string) (string, bool)) pgx.QueryTracer {
	return &slowQueryTracer{
		threshold: observability.ResolveSlowQueryThreshold(lookup),
		now:       time.Now,
		logger:    slog.Default(),
	}
}

func (t *slowQueryTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	// 仅保留 SQL 模板文本与开始时间，绝不采集 data.Args 绑定参数值，避免敏感凭据或 PII 落盘。
	return context.WithValue(ctx, querySpanKey{}, querySpan{sql: data.SQL, start: t.now()})
}

func (t *slowQueryTracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	span, ok := ctx.Value(querySpanKey{}).(querySpan)
	if !ok {
		return
	}
	observability.RecordQueryExecution(ctx, span.sql, t.now().Sub(span.start), data.Err, t.threshold, t.logger)
}

func (r *PostgresRepository) FindActiveExternalIdentityLink(ctx context.Context, organizationID, provider, externalTenantID, issuer, subject string) (IdentityLink, error) {
	var link IdentityLink
	err := r.query.QueryRow(ctx, `SELECT organization_id::text,connection_id,provider,external_tenant_id,issuer,subject,external_union_id,user_id::text,status,created_at,deactivated_at FROM identity_links WHERE organization_id=$1 AND provider=$2 AND external_tenant_id=$3 AND issuer=$4 AND subject=$5 AND status='active' AND deactivated_at IS NULL`, organizationID, provider, externalTenantID, issuer, subject).Scan(&link.OrganizationID, &link.ConnectionID, &link.Provider, &link.ExternalTenantID, &link.Issuer, &link.Subject, &link.ExternalUnionID, &link.UserID, &link.Status, &link.CreatedAt, &link.DeactivatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return link, err
}

func (r *PostgresRepository) FindActiveExternalIdentityLinkByUnionID(ctx context.Context, organizationID, provider, externalTenantID, unionID string) (IdentityLink, error) {
	return r.findActiveExternalIdentityLink(ctx, `
SELECT organization_id::text,connection_id,provider,external_tenant_id,issuer,subject,external_union_id,user_id::text,status,created_at,deactivated_at
FROM identity_links
WHERE organization_id=$1
  AND (CASE lower(provider) WHEN 'feishu' THEN 'lark' ELSE lower(provider) END) = (CASE lower($2) WHEN 'feishu' THEN 'lark' ELSE lower($2) END)
  AND external_tenant_id=$3
  AND external_union_id=$4
  AND status='active' AND deactivated_at IS NULL
ORDER BY created_at ASC
LIMIT 1`, organizationID, provider, externalTenantID, strings.TrimSpace(unionID))
}

func (r *PostgresRepository) FindActiveExternalIdentityLinkBySubject(ctx context.Context, organizationID, provider, externalTenantID, subject string) (IdentityLink, error) {
	return r.findActiveExternalIdentityLink(ctx, `
SELECT organization_id::text,connection_id,provider,external_tenant_id,issuer,subject,external_union_id,user_id::text,status,created_at,deactivated_at
FROM identity_links
WHERE organization_id=$1
  AND lower(provider)=lower($2)
  AND external_tenant_id=$3
  AND subject=$4
  AND status='active' AND deactivated_at IS NULL
ORDER BY created_at ASC
LIMIT 1`, organizationID, provider, externalTenantID, strings.TrimSpace(subject))
}

func (r *PostgresRepository) findActiveExternalIdentityLink(ctx context.Context, query string, args ...any) (IdentityLink, error) {
	var link IdentityLink
	err := r.query.QueryRow(ctx, query, args...).Scan(&link.OrganizationID, &link.ConnectionID, &link.Provider, &link.ExternalTenantID, &link.Issuer, &link.Subject, &link.ExternalUnionID, &link.UserID, &link.Status, &link.CreatedAt, &link.DeactivatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return link, err
}

func (r *PostgresRepository) UpdateIdentityLinkUnionID(ctx context.Context, organizationID, connectionID, provider, externalTenantID, issuer, subject, unionID string) error {
	trimmed := strings.TrimSpace(unionID)
	if trimmed == "" {
		return nil
	}
	_, err := r.query.Exec(ctx, `UPDATE identity_links SET external_union_id=$7 WHERE organization_id=$1 AND connection_id=$2 AND provider=$3 AND external_tenant_id=$4 AND issuer=$5 AND subject=$6 AND status='active' AND deactivated_at IS NULL AND external_union_id=''`,
		organizationID, connectionID, provider, externalTenantID, issuer, subject, trimmed)
	return mapPGError(err)
}
