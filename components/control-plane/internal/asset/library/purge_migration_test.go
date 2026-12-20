package assetlibrary_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPurgeRemovedPlatformBuiltinMCPsMigrationIsIdempotentAndPreservesOfficialRemotePresets(t *testing.T) {
	pool, err := pgxpool.New(context.Background(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	const (
		removedTasks     = "9597f447-5234-5fea-8a12-3d9d37e1a473"
		removedKnowledge = "39ddcae2-2f06-5d16-bc3c-822c13fb0379"
		removedProjects  = "025adb25-63d5-5515-b072-85c21752cf75"
		context7ID       = "492a148e-c2e3-5405-a507-afee33d91581"
	)

	policySQL, err := assetlibrary.MigrationFiles.ReadFile("migrations/006_builtin_mcp_policy.sql")
	if err != nil {
		t.Fatal(err)
	}
	purgeSQL, err := assetlibrary.MigrationFiles.ReadFile("migrations/012_purge_removed_platform_builtin_mcps.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), string(policySQL)); err != nil {
		t.Fatal(err)
	}

	if _, err := pool.Exec(t.Context(), `
CREATE TABLE IF NOT EXISTS skybot_installed_capabilities (user_id TEXT NOT NULL, kind TEXT NOT NULL, capability_id TEXT NOT NULL, source_type TEXT NOT NULL, origin_workspace_id TEXT NOT NULL DEFAULT '', enabled BOOLEAN NOT NULL DEFAULT TRUE, installed_at TIMESTAMPTZ NOT NULL DEFAULT now(), updated_at TIMESTAMPTZ NOT NULL DEFAULT now(), PRIMARY KEY (user_id, kind, capability_id));
CREATE TABLE IF NOT EXISTS environment_config_environments (id TEXT PRIMARY KEY, capabilities JSONB NOT NULL DEFAULT '[]'::jsonb);
CREATE TABLE IF NOT EXISTS environment_config_templates (artifact_kind TEXT NOT NULL, artifact_id TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS environment_config_releases (artifact_kind TEXT NOT NULL, artifact_id TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS environment_config_snapshots (artifact_kind TEXT NOT NULL, artifact_id TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS environment_config_values (artifact_kind TEXT NOT NULL, artifact_id TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS fusion_employee (employee_id TEXT PRIMARY KEY, configuration JSONB NOT NULL DEFAULT '{}'::jsonb);
CREATE TABLE IF NOT EXISTS autopilot_managed_agents (workspace_id TEXT NOT NULL, id TEXT NOT NULL, body JSONB NOT NULL);
CREATE TABLE IF NOT EXISTS autopilot_managed_agent_versions (workspace_id TEXT NOT NULL, agent_id TEXT NOT NULL, version INT NOT NULL, body JSONB NOT NULL);
CREATE TABLE IF NOT EXISTS workflow_stage_definitions (workspace_id TEXT NOT NULL, name TEXT NOT NULL, draft JSONB);
CREATE TABLE IF NOT EXISTS workflow_stage_releases (workspace_id TEXT NOT NULL, name TEXT NOT NULL, version TEXT NOT NULL, spec JSONB NOT NULL);
CREATE TABLE IF NOT EXISTS workflow_flow_definitions (workspace_id TEXT NOT NULL, name TEXT NOT NULL, draft JSONB);
CREATE TABLE IF NOT EXISTS workflow_flow_releases (workspace_id TEXT NOT NULL, name TEXT NOT NULL, version TEXT NOT NULL, spec JSONB NOT NULL);
`); err != nil {
		t.Fatal(err)
	}

	if _, err := pool.Exec(t.Context(), `
INSERT INTO marketplace_builtin_mcp_policies(asset_id, enabled, allowed_tools, revision, updated_by, updated_at) VALUES
  ($1::uuid, true, '[]'::jsonb, 1, 'admin', now()),
  ($4::uuid, true, '["query-docs"]'::jsonb, 1, 'admin', now());
INSERT INTO marketplace_builtin_mcp_policy_audit(asset_id, revision, enabled, allowed_tools, updated_by, updated_at) VALUES
  ($2::uuid, 1, true, '[]'::jsonb, 'admin', now()),
  ($4::uuid, 1, true, '["query-docs"]'::jsonb, 'admin', now());
INSERT INTO skybot_installed_capabilities(user_id, kind, capability_id, source_type) VALUES
  ('u1', 'mcp', $1, 'asset'),
  ('u1', 'mcp', $3, 'asset'),
  ('u1', 'mcp', $4, 'asset');
INSERT INTO environment_config_environments(id, capabilities) VALUES
  ('env-1', jsonb_build_array(jsonb_build_object('kind','mcp','ref','mcp/'||$2||'@1.0.0'), jsonb_build_object('kind','mcp','ref','mcp/'||$4||'@1.0.0')));
INSERT INTO environment_config_templates VALUES ('mcp', $3), ('mcp', $4);
INSERT INTO environment_config_releases VALUES ('mcp', $3), ('mcp', $4);
INSERT INTO environment_config_snapshots VALUES ('mcp', $3), ('mcp', $4);
INSERT INTO environment_config_values VALUES ('mcp', $3), ('mcp', $4);
INSERT INTO fusion_employee VALUES ('emp-1', jsonb_build_object('capabilities', jsonb_build_array(jsonb_build_object('assetId',$1,'kind','mcp'), jsonb_build_object('assetId',$4,'kind','mcp'))));
INSERT INTO autopilot_managed_agents VALUES ('ws', 'a1', jsonb_build_object('mcpBindings', jsonb_build_array(jsonb_build_object('mcpId',$2), jsonb_build_object('mcpId',$4))));
INSERT INTO autopilot_managed_agent_versions VALUES ('ws', 'a1', 1, jsonb_build_object('snapshot', jsonb_build_object('mcpBindings', jsonb_build_array(jsonb_build_object('mcpId',$3), jsonb_build_object('mcpId',$4)))));
INSERT INTO workflow_stage_definitions VALUES ('ws', 's1', jsonb_build_object('spec', jsonb_build_object('mcp', jsonb_build_array($1||'@1.0.0', $4||'@1.0.0'))));
INSERT INTO workflow_stage_releases VALUES ('ws', 's1', '1.0.0', jsonb_build_object('mcp', jsonb_build_array($2||'@1.0.0', $4||'@1.0.0')));
INSERT INTO workflow_flow_definitions VALUES ('ws', 'f1', jsonb_build_object('spec', jsonb_build_object('worknodes', jsonb_build_array(jsonb_build_object('id','n1','mcp', jsonb_build_array($3||'@1.0.0', $4||'@1.0.0'))))));
INSERT INTO workflow_flow_releases VALUES ('ws', 'f1', '1.0.0', jsonb_build_object('worknodes', jsonb_build_array(jsonb_build_object('id','n1','mcp', jsonb_build_array($1||'@1.0.0', $4||'@1.0.0')))));
`, removedTasks, removedKnowledge, removedProjects, context7ID); err != nil {
		t.Fatal(err)
	}

	for attempt := range 2 {
		if _, err := pool.Exec(t.Context(), string(purgeSQL)); err != nil {
			t.Fatalf("purge attempt %d: %v", attempt+1, err)
		}
	}

	var policyCount, auditCount, skybotCount, envTmplCount int
	_ = pool.QueryRow(t.Context(), `SELECT count(*) FROM marketplace_builtin_mcp_policies`).Scan(&policyCount)
	_ = pool.QueryRow(t.Context(), `SELECT count(*) FROM marketplace_builtin_mcp_policy_audit`).Scan(&auditCount)
	_ = pool.QueryRow(t.Context(), `SELECT count(*) FROM skybot_installed_capabilities`).Scan(&skybotCount)
	_ = pool.QueryRow(t.Context(), `SELECT count(*) FROM environment_config_templates`).Scan(&envTmplCount)
	if policyCount != 1 || auditCount != 1 || skybotCount != 1 || envTmplCount != 1 {
		t.Fatalf("unexpected remaining counts: policy=%d audit=%d skybot=%d tmpl=%d", policyCount, auditCount, skybotCount, envTmplCount)
	}

	for _, query := range []string{
		`SELECT capabilities FROM environment_config_environments WHERE id='env-1'`,
		`SELECT configuration FROM fusion_employee WHERE employee_id='emp-1'`,
		`SELECT body FROM autopilot_managed_agents WHERE id='a1'`,
		`SELECT body FROM autopilot_managed_agent_versions WHERE agent_id='a1'`,
		`SELECT draft FROM workflow_stage_definitions WHERE name='s1'`,
		`SELECT spec FROM workflow_stage_releases WHERE name='s1'`,
		`SELECT draft FROM workflow_flow_definitions WHERE name='f1'`,
		`SELECT spec FROM workflow_flow_releases WHERE name='f1'`,
	} {
		var raw json.RawMessage
		if err := pool.QueryRow(t.Context(), query).Scan(&raw); err != nil {
			t.Fatal(query, err)
		}
		text := string(raw)
		for _, dead := range []string{removedTasks, removedKnowledge, removedProjects} {
			if strings.Contains(text, dead) {
				t.Fatalf("query %q retained dead ID %s: %s", query, dead, text)
			}
		}
		if !strings.Contains(text, context7ID) {
			t.Fatalf("query %q dropped context7 %s: %s", query, context7ID, text)
		}
	}
}
