package assetlibrary_test

import (
	"errors"
	"testing"

	environmentconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestPostgresRemovesRetiredAssetsWithoutRetargetingReferences(t *testing.T) {
	service, owner, pool := savedPostgresFixture(t)
	shared, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{
		Kind: assetlibrary.KindMCP, Name: "weather", DisplayName: "Weather", WorkspaceID: "saved-workspace", SaveCurrent: true,
		Content: []byte(`{"mcpServers":{"weather":{"url":"https://weather.example.test"}}}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(t.Context(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	// 重建旧库允许的两条同名记录与同一作者的工作区成员关系。
	exec(`ALTER TABLE marketplace_assets DROP CONSTRAINT marketplace_assets_shared_scope_check,
		ALTER COLUMN maintenance_workspace_id DROP NOT NULL, ALTER COLUMN origin_workspace_id DROP NOT NULL;
		ALTER TABLE marketplace_asset_releases DROP CONSTRAINT marketplace_asset_releases_scope_check,
		ALTER COLUMN workspace_id DROP NOT NULL;
		ALTER TABLE marketplace_asset_aliases DROP CONSTRAINT marketplace_asset_aliases_scope_check;
		DROP INDEX marketplace_assets_kind_name_unique;
		CREATE UNIQUE INDEX marketplace_assets_personal_kind_name_unique ON marketplace_assets(author_user_id,kind,name)
		WHERE current_scope='self'`)
	old := uuid.NewString()
	exec(`INSERT INTO marketplace_assets(id,kind,name,display_name,current_scope,status,author_user_id,latest_version,revision,created_at,updated_at)
		VALUES ($1,'mcp','weather','Private weather','self','active',$2,'1.0.0',1,now(),now())`, old, owner.SubjectID)
	implicit := uuid.NewString()
	exec(`INSERT INTO marketplace_assets(id,kind,name,display_name,current_scope,status,author_user_id,origin_workspace_id,maintenance_workspace_id,revision,created_at,updated_at)
		VALUES ($1,'skill','auto-assigned','Auto','workspace','active',$2,'saved-workspace','saved-workspace',2,now(),now())`, implicit, owner.SubjectID)
	exec(`INSERT INTO marketplace_asset_aliases VALUES('self',$1,'skill','auto-assigned',$2,false,now())`, owner.SubjectID, implicit)
	exec(`CREATE TABLE http_idempotency_records(operation_id text,response_body bytea)`)
	exec(`INSERT INTO http_idempotency_records VALUES
		('/api/v1/marketplace/asset-save-draft',convert_to($1,'UTF8')),
		('platform-assistant:marketplaceAssetPublish',convert_to('{"scope":"self"}','UTF8')),
		('/api/v1/marketplace/asset-save-draft',convert_to($2,'UTF8'))`, implicit, shared.ID)
	exec(`INSERT INTO marketplace_asset_drafts SELECT $1,content,revision,updated_by,updated_at FROM marketplace_asset_drafts WHERE asset_id=$2`, old, shared.ID)
	exec(`INSERT INTO marketplace_asset_releases SELECT gen_random_uuid(),$1,version,'self',NULL,content,digest,notes,published_by,published_at
		FROM marketplace_asset_releases WHERE asset_id=$2`, old, shared.ID)
	exec(`INSERT INTO marketplace_asset_aliases VALUES('self',$1,'mcp','weather',$2,true,now())`, owner.SubjectID, old)
	exec(`INSERT INTO marketplace_asset_events VALUES(gen_random_uuid(),$1,'asset.created',$2,1,'{}',now())`, old, owner.SubjectID)

	config, err := environmentconfig.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := config.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO environment_config_values(environment_id,artifact_kind,artifact_id,key,ciphertext,key_version,revision,updated_by,updated_at)
		VALUES ('default','mcp',$1,'TOKEN','retired','test',1,'owner',now()),
		       ('default','mcp',$2,'TOKEN','shared','test',1,'owner',now()),
		       ('default','','','TOKEN','account','test',1,'owner',now())`, old, shared.ID)

	repo, err := assetlibrary.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := repo.Migrate(t.Context()); err != nil {
			t.Fatal(err)
		}
		if _, err := service.Get(t.Context(), owner, old); !errors.Is(err, assetlibrary.ErrNotFound) {
			t.Fatalf("retired ID still resolved: %v", err)
		}
		if _, err := service.Get(t.Context(), owner, implicit); !errors.Is(err, assetlibrary.ErrNotFound) {
			t.Fatalf("implicitly reassigned draft survived: %v", err)
		}
		var receipts int
		if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM http_idempotency_records`).Scan(&receipts); err != nil || receipts != 1 {
			t.Fatalf("idempotency receipts = %d, err %v", receipts, err)
		}
		var remaining, retired int
		if err := pool.QueryRow(t.Context(), `SELECT count(*), count(*) FILTER (WHERE artifact_id=$1)
			FROM environment_config_values WHERE key='TOKEN'`, old).Scan(&remaining, &retired); err != nil || remaining != 2 || retired != 0 {
			t.Fatalf("remaining credential bindings = %d, retired = %d, err %v", remaining, retired, err)
		}
		got, err := service.Get(t.Context(), owner, shared.ID)
		if err != nil || got.Scope != assetlibrary.ScopeWorkspace || got.Revision != shared.Revision || len(got.Releases) != 1 || got.Releases[0].ID != shared.Releases[0].ID {
			t.Fatalf("shared asset changed: %+v, %v", got, err)
		}
	}
	for _, sql := range []string{
		`UPDATE marketplace_assets SET current_scope='self' WHERE id=$1`,
		`UPDATE marketplace_asset_releases SET scope='self' WHERE asset_id=$1`,
		`UPDATE marketplace_asset_aliases SET scope='self' WHERE asset_id=$1`,
	} {
		_, err := pool.Exec(t.Context(), sql, shared.ID)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23514" {
			t.Fatalf("database accepted retired scope or failed for an unrelated reason: %v", err)
		}
	}
}
