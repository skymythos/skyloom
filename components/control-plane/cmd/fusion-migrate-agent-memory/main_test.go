package main

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/migrator"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

func TestCLIMissingDatabaseURLFailsCleanly(t *testing.T) {
	t.Setenv("FUSION_DATABASE_URL", "")
	var out bytes.Buffer
	cmd := newRootCommand(&out)
	cmd.SetArgs([]string{"--dry-run"})
	if err := cmd.Execute(); err == nil {
		t.Fatal("expected missing database URL error")
	}
}

func TestCLIDryRunWithIsolatedPG(t *testing.T) {
	dsn := pgtest.Isolated(t)
	var out bytes.Buffer
	cmd := newRootCommand(&out)
	cmd.SetArgs([]string{"--database-url", dsn, "--dry-run", "--skip-vacuum"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	var rep migrator.Report
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("invalid json output %q: %v", out.String(), err)
	}
	if rep.MissingSourceNote == "" {
		t.Fatalf("expected MissingSourceNote on empty DB, got %+v", rep)
	}
}
