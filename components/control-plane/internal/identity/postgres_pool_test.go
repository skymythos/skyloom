package identity

import (
	"testing"
	"time"
)

func TestParsePostgresPoolConfigDefaultsAndOverrides(t *testing.T) {
	cfg, err := parsePostgresPoolConfig("postgres://user:pass@localhost:5432/fusion", nil)
	if err != nil {
		t.Fatalf("parse default config: %v", err)
	}
	if cfg.MaxConns < 16 {
		t.Fatalf("MaxConns = %d, want >= 16", cfg.MaxConns)
	}
	if cfg.MinConns != 2 || cfg.MaxConnLifetime != 30*time.Minute || cfg.MaxConnIdleTime != 5*time.Minute || cfg.HealthCheckPeriod != time.Minute {
		t.Fatalf("unexpected pool lifecycle config: min=%d life=%v idle=%v hc=%v", cfg.MinConns, cfg.MaxConnLifetime, cfg.MaxConnIdleTime, cfg.HealthCheckPeriod)
	}
	if cfg.ConnConfig.RuntimeParams["statement_timeout"] != "60000" || cfg.ConnConfig.RuntimeParams["idle_in_transaction_session_timeout"] != "60000" {
		t.Fatalf("unexpected runtime timeouts: %+v", cfg.ConnConfig.RuntimeParams)
	}

	env := map[string]string{
		"FUSION_PG_MAX_CONNS":            "2",
		"FUSION_PG_STATEMENT_TIMEOUT_MS": "0",
	}
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	overridden, err := parsePostgresPoolConfig("postgres://user:pass@localhost:5432/fusion", lookup)
	if err != nil {
		t.Fatalf("parse overridden config: %v", err)
	}
	if overridden.MaxConns != 4 {
		t.Fatalf("clamped MaxConns = %d, want 4", overridden.MaxConns)
	}
	if _, exists := overridden.ConnConfig.RuntimeParams["statement_timeout"]; exists {
		t.Fatal("expected statement_timeout disabled when env=0")
	}

	dsnExplicit, err := parsePostgresPoolConfig("postgres://user:pass@localhost:5432/fusion?pool_max_conns=24&statement_timeout=15000", nil)
	if err != nil {
		t.Fatalf("parse explicit DSN: %v", err)
	}
	if dsnExplicit.MaxConns != 24 || dsnExplicit.ConnConfig.RuntimeParams["statement_timeout"] != "15000" {
		t.Fatalf("explicit DSN overridden: MaxConns=%d params=%+v", dsnExplicit.MaxConns, dsnExplicit.ConnConfig.RuntimeParams)
	}
	if cfg.ConnConfig.Tracer == nil {
		t.Fatal("expected slow query tracer configured on pgxpool")
	}
}
