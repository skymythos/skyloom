package command

import (
	"context"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	defaultGatewayPGMaxConnLifetime         = 30 * time.Minute
	defaultGatewayPGMaxConnIdleTime         = 5 * time.Minute
	defaultGatewayPGHealthCheckPeriod       = time.Minute
	defaultGatewayPGTimeoutMS               = "60000"
	minGatewayPGMaxConns              int32 = 4
	maxGatewayPGMaxConns                    = 1024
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

func resolveGatewayPGMaxConns(databaseURL string, lookup func(string) (string, bool)) int32 {
	if n, ok := lookupEnvInt(lookup, "FUSION_PG_MAX_CONNS"); ok {
		bounded := min(max(n, int(minGatewayPGMaxConns)), maxGatewayPGMaxConns)
		return int32(bounded) // #nosec G115 -- bounded 已限制在 [4, 1024]。
	}
	if strings.Contains(databaseURL, "pool_max_conns=") {
		return 0
	}
	cpus := min(max(runtime.NumCPU(), 1), 256)
	return max(int32(16), int32(cpus)*4) // #nosec G115 -- cpus 已限制在 [1, 256]。
}

func applyGatewayPoolLifecycle(cfg *pgxpool.Config, databaseURL string) {
	if cfg.MinConns == 0 && !strings.Contains(databaseURL, "pool_min_conns=") {
		cfg.MinConns = min(int32(2), cfg.MaxConns)
	}
	if !strings.Contains(databaseURL, "pool_max_conn_lifetime=") {
		cfg.MaxConnLifetime = defaultGatewayPGMaxConnLifetime
	}
	if !strings.Contains(databaseURL, "pool_max_conn_idle_time=") {
		cfg.MaxConnIdleTime = defaultGatewayPGMaxConnIdleTime
	}
	if !strings.Contains(databaseURL, "pool_health_check_period=") {
		cfg.HealthCheckPeriod = defaultGatewayPGHealthCheckPeriod
	}
}

func applyGatewayPGTimeouts(params map[string]string, lookup func(string) (string, bool)) {
	if _, exists := params["idle_in_transaction_session_timeout"]; !exists {
		params["idle_in_transaction_session_timeout"] = defaultGatewayPGTimeoutMS
	}
	if _, exists := params["statement_timeout"]; exists {
		return
	}
	timeout := defaultGatewayPGTimeoutMS
	if ms, ok := lookupEnvInt(lookup, "FUSION_PG_STATEMENT_TIMEOUT_MS"); ok && ms >= 0 {
		if ms == 0 {
			return
		}
		timeout = strconv.Itoa(ms)
	}
	params["statement_timeout"] = timeout
}

func parseGatewayPoolConfig(databaseURL string, lookup func(string) (string, bool)) (*pgxpool.Config, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, err
	}
	if maxConns := resolveGatewayPGMaxConns(databaseURL, lookup); maxConns > 0 {
		cfg.MaxConns = maxConns
	}
	applyGatewayPoolLifecycle(cfg, databaseURL)
	if cfg.ConnConfig.RuntimeParams == nil {
		cfg.ConnConfig.RuntimeParams = map[string]string{}
	}
	applyGatewayPGTimeouts(cfg.ConnConfig.RuntimeParams, lookup)
	cfg.ConnConfig.Tracer = newGatewayQueryTracer(lookup)
	return cfg, nil
}

func openGatewayPool(ctx context.Context, databaseURL string, getenv func(string) string) (*pgxpool.Pool, error) {
	var lookup func(string) (string, bool)
	if getenv != nil {
		lookup = func(k string) (string, bool) {
			v := getenv(k)
			return v, v != ""
		}
	}
	cfg, err := parseGatewayPoolConfig(databaseURL, lookup)
	if err != nil {
		return nil, err
	}
	return pgxpool.NewWithConfig(ctx, cfg)
}
