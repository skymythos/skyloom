package openapikey_test

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"testing"
	"time"

	knowledgesync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/openapikey"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresMigrateLegacyAndIdempotency(t *testing.T) {
	dsn := pgtest.Isolated(t)
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatalf("connect isolated db: %v", err)
	}
	defer pool.Close()

	// 先创建真实存量旧表（含真实列 task_config）并注入测试数据（含 agent_flow_tokens 同哈希重复行）
	_, err = pool.Exec(t.Context(), `
		CREATE TABLE agent_flow_tokens(
			id text PRIMARY KEY, workspace_id text NOT NULL, definition_id text NOT NULL DEFAULT '',
			name text NOT NULL, scopes text[] NOT NULL, secret_hash bytea NOT NULL,
			created_by text NOT NULL, created_at timestamptz NOT NULL DEFAULT now(),
			expires_at timestamptz NOT NULL, last_used_at timestamptz,
			revoked_at timestamptz, revoked_by text NOT NULL DEFAULT ''
		);
	`)
	if err != nil {
		t.Fatalf("seed agent_flow_tokens table: %v", err)
	}
	syncRepo, err := knowledgesync.NewPostgresRepository(pool)
	if err != nil {
		t.Fatalf("construct knowledge sync repository: %v", err)
	}
	if err = syncRepo.Migrate(t.Context()); err != nil {
		t.Fatalf("migrate real knowledge sync schema: %v", err)
	}

	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	fskSecret := base64.RawURLEncoding.EncodeToString([]byte("12345678901234567890123456789012"))
	fskHash := sha256.Sum256([]byte(fskSecret))
	kskSecret := base64.RawURLEncoding.EncodeToString([]byte("abcdefghijklmnopqrstuvwx01234567"))
	kskToken := "ksk_" + kskSecret
	kskHash := sha256.Sum256([]byte(kskToken))

	_, err = pool.Exec(t.Context(), `
		INSERT INTO agent_flow_tokens(id,workspace_id,definition_id,name,scopes,secret_hash,created_by,created_at,expires_at,revoked_at) VALUES
		('oldrevoked12','ws-pg','flow-1','已吊销旧行',ARRAY['runs:create'],$1,'u-admin',$2,$3,$2),
		('abcdef234567','ws-pg','flow-1','现行有效行',ARRAY['runs:create'],$1,'u-admin',$4,$3,NULL)
	`, fskHash[:], now.Add(-time.Hour), now.AddDate(0, 0, 30), now)
	if err == nil {
		_, err = pool.Exec(t.Context(), `
			INSERT INTO document_sync_roots(
				id, connection_id, provider, workspace_id, project_id, external_root_id,
				poll_interval_ns, paused, status, revision, task_config
			) VALUES (
				'task-crm', 'conn-api', 'api', 'ws-pg', '', 'ext-crm',
				60000000000, false, 'active', 1, '{"name":"CRM 同步","apiSourceName":"CRM"}'::jsonb
			)
		`)
	}
	if err == nil {
		_, err = pool.Exec(t.Context(), `
			INSERT INTO document_sync_import_tokens(id,workspace_id,task_id,created_by,created_at,expires_at,secret_hash,target_hash) VALUES
			('legacy-ksk-uuid-1','ws-pg','task-crm','u-admin',$1,$2,$3,'hash-abc')
		`, now.Add(-time.Hour), now.AddDate(0, 0, 30), kskHash[:])
	}
	if err != nil {
		t.Fatalf("insert legacy rows: %v", err)
	}

	// 两次连续迁移必须完全幂等
	if err = openapikey.Migrate(t.Context(), pool); err != nil {
		t.Fatalf("first Migrate: %v", err)
	}
	if err = openapikey.Migrate(t.Context(), pool); err != nil {
		t.Fatalf("second idempotent Migrate: %v", err)
	}

	store := openapikey.PostgresStore{Pool: pool}
	keys, err := store.ListWorkspace(t.Context(), "ws-pg")
	if err != nil || len(keys) != 2 {
		t.Fatalf("expected 2 migrated keys, got err=%v len=%d", err, len(keys))
	}
	var kskMigratedName string
	for _, item := range keys {
		if item.ID == "legacy-ksk-uuid-1" {
			kskMigratedName = item.Name
		}
	}
	if kskMigratedName != "知识同步导入 - CRM 同步" {
		t.Fatalf("unexpected migrated ksk name: got %q", kskMigratedName)
	}

	svc := openapikey.Service{
		Store:     store,
		Now:       func() time.Time { return now },
		TouchSync: true,
	}
	fskCaller, err := svc.Authenticate(t.Context(), "fsk_abcdef234567_"+fskSecret)
	if err != nil || !fskCaller.Allows(openapikey.ScopeAutomationRunsCreate, openapikey.ResourceAutomationFlow, "flow-1") {
		t.Fatalf("migrated fsk auth failed: err=%v caller=%+v", err, fskCaller)
	}
	kskCaller, err := svc.Authenticate(t.Context(), kskToken)
	if err != nil || kskCaller.LegacyConstraints == nil || kskCaller.LegacyConstraints.TargetHash != "hash-abc" {
		t.Fatalf("migrated ksk auth failed: err=%v caller=%+v", err, kskCaller)
	}

	// 测试 PostgresStore 轮换升级与吊销后不可续期
	admin := adminPrincipal("u-admin", "ws-pg")
	rotated, err := svc.Rotate(t.Context(), admin, openapikey.RotateInput{
		WorkspaceID: "ws-pg", KeyID: kskCaller.KeyID, ExpectedRevision: 1,
	})
	if err != nil || rotated.Key.HashScheme != openapikey.HashSchemeFokV1 {
		t.Fatalf("postgres Rotate failed: err=%v key=%+v", err, rotated.Key)
	}
	if _, err = svc.Authenticate(t.Context(), rotated.Token); err != nil {
		t.Fatalf("rotated fok token auth failed: %v", err)
	}
	revoked, err := svc.Revoke(t.Context(), admin, "ws-pg", kskCaller.KeyID, rotated.Key.Revision)
	if err != nil {
		t.Fatalf("postgres Revoke failed: %v", err)
	}
	if _, err = svc.Renew(t.Context(), admin, openapikey.RenewInput{
		WorkspaceID: "ws-pg", KeyID: kskCaller.KeyID, ExpectedRevision: revoked.Revision, ExpiresInDays: new(60),
	}); !errors.Is(err, openapikey.ErrRevokedImmutable) {
		t.Fatalf("expected ErrRevokedImmutable on postgres, got %v", err)
	}
	events, err := svc.ListEvents(t.Context(), admin, "ws-pg", kskCaller.KeyID, 20)
	if err != nil || len(events) < 3 {
		t.Fatalf("expected audit events on postgres, got err=%v len=%d", err, len(events))
	}
}
