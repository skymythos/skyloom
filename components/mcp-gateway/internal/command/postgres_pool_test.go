package command

import (
	"testing"
	"time"
)

func TestParseGatewayPoolConfig(t *testing.T) {
	cfg, err := parseGatewayPoolConfig("postgres://user:pass@localhost:5432/gateway", nil)
	if err != nil {
		t.Fatalf("parse gateway pool config: %v", err)
	}
	if cfg.MaxConns < 16 || cfg.MinConns != 2 || cfg.MaxConnLifetime != 30*time.Minute || cfg.HealthCheckPeriod != time.Minute {
		t.Fatalf("unexpected gateway pool settings: max=%d min=%d life=%v", cfg.MaxConns, cfg.MinConns, cfg.MaxConnLifetime)
	}
	if cfg.ConnConfig.RuntimeParams["statement_timeout"] != "60000" || cfg.ConnConfig.RuntimeParams["idle_in_transaction_session_timeout"] != "60000" {
		t.Fatalf("unexpected gateway timeouts: %+v", cfg.ConnConfig.RuntimeParams)
	}
	if cfg.ConnConfig.Tracer == nil {
		t.Fatal("expected slow query tracer configured on gateway pgxpool")
	}
}
