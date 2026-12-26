package enterpriseconnector

import (
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

func TestIMApplicationClaimedErrorWrapsAndFormats(t *testing.T) {
	err := &IMApplicationClaimedError{
		AppID:      "cli_abc",
		HolderKind: "managed_agent",
		HolderName: "财务助手",
		HolderID:   "agent-1",
	}
	if !errors.Is(err, ErrIMApplicationClaimed) {
		t.Fatalf("expected errors.Is(ErrIMApplicationClaimed), got %v", err)
	}
	if !strings.Contains(err.Error(), "财务助手") {
		t.Fatalf("expected holder name in error, got %q", err.Error())
	}
	if got := normalizeIMProviderFamily("feishu"); got != "lark" {
		t.Fatalf("normalizeIMProviderFamily(feishu) = %q, want lark", got)
	}
}

func TestPostgresCheckIMApplicationClaimPrechecksOtherHolderAndAllowsSelf(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repo, err := NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if err := repo.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`CREATE TABLE IF NOT EXISTS im_application_claims (provider_family text NOT NULL, app_id text NOT NULL, connection_table text NOT NULL, connection_id text NOT NULL, PRIMARY KEY (provider_family, app_id))`,
		`CREATE TABLE IF NOT EXISTS autopilot_managed_agents (workspace_id text NOT NULL, id text NOT NULL, slug text NOT NULL, body jsonb NOT NULL, PRIMARY KEY (workspace_id, id))`,
		`CREATE TABLE IF NOT EXISTS autopilot_im_connections (id text PRIMARY KEY, workspace_id text NOT NULL, agent_id text NOT NULL)`,
		`INSERT INTO autopilot_managed_agents(workspace_id, id, slug, body) VALUES ('ws-1', 'ma-1', 'smart-bot', '{"name":"智能对话助手"}')`,
		`INSERT INTO autopilot_im_connections(id, workspace_id, agent_id) VALUES ('aim-1', 'ws-1', 'ma-1')`,
		`INSERT INTO im_application_claims(provider_family, app_id, connection_table, connection_id) VALUES ('lark', 'cli_agent_owned', 'autopilot_im_connections', 'aim-1')`,
		`INSERT INTO im_application_claims(provider_family, app_id, connection_table, connection_id) VALUES ('lark', 'cli_self_owned', 'enterprise_connector_provider_configs', 'org-1:feishu')`,
		`INSERT INTO im_application_claims(provider_family, app_id, connection_table, connection_id) VALUES ('lark', 'cli_legacy_bot', 'im_bot_connections', 'bot-1')`,
	} {
		if _, err := pool.Exec(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	var claimed *IMApplicationClaimedError
	err = repo.CheckIMApplicationClaim(ctx, "org-1", "feishu", "cli_agent_owned")
	if !errors.As(err, &claimed) || claimed.HolderKind != "managed_agent" || claimed.HolderName != "智能对话助手" {
		t.Fatalf("agent conflict = %T %v", err, err)
	}
	claimed = nil
	err = repo.CheckIMApplicationClaim(ctx, "org-1", "feishu", "cli_legacy_bot")
	if !errors.As(err, &claimed) || claimed.HolderKind != "platform_bot" {
		t.Fatalf("legacy bot conflict = %T %v", err, err)
	}
	if err := repo.CheckIMApplicationClaim(ctx, "org-1", "feishu", "cli_self_owned"); err != nil {
		t.Fatalf("self claim should pass, got %v", err)
	}
	if err := repo.CheckIMApplicationClaim(ctx, "org-1", "feishu", "cli_free"); err != nil {
		t.Fatalf("unclaimed app should pass, got %v", err)
	}
}
