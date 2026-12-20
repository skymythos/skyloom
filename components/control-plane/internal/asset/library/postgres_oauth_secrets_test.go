package assetlibrary_test

import (
	"encoding/json"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"strings"
	"testing"
)

func TestPostgresOAuthSecretsEncryptMigrationAndPreserveHistoricalExecution(t *testing.T) {
	service, owner, pool := savedPostgresFixture(t)
	cipher := oauthCipher(t)
	if err := service.SetSecretCipher(t.Context(), cipher); err != nil {
		t.Fatal(err)
	}
	created, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{SaveCurrent: true, Kind: assetlibrary.KindMCP, Name: "oauth-tools", DisplayName: "OAuth Tools", Scope: assetlibrary.ScopePublic, WorkspaceID: "saved-workspace", Content: oauthContent("replace", "pg-oauth-private")})
	if err != nil {
		t.Fatal(err)
	}
	assertEncrypted := func() {
		t.Helper()
		var draft, release string
		if err = pool.QueryRow(t.Context(), `SELECT content::text FROM marketplace_asset_drafts WHERE asset_id=$1`, created.ID).Scan(&draft); err != nil {
			t.Fatal(err)
		}
		if err = pool.QueryRow(t.Context(), `SELECT content::text FROM marketplace_asset_releases WHERE asset_id=$1 ORDER BY published_at LIMIT 1`, created.ID).Scan(&release); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(draft, "pg-oauth-private") || strings.Contains(release, "pg-oauth-private") || !strings.Contains(draft, assetlibrary.OAuthCipherPrefix) || !strings.Contains(release, assetlibrary.OAuthCipherPrefix) {
			t.Fatal("OAuth app secret plaintext in persisted definition")
		}
	}
	assertEncrypted()
	version, digest, revision := created.LatestVersion, created.Releases[0].Digest, created.Revision
	// Simulate data saved by the earlier implementation, then rerun the in-place startup upgrade.
	plaintext := oauthContent("", "pg-oauth-private")
	if _, err = pool.Exec(t.Context(), `UPDATE marketplace_asset_drafts SET content=$2 WHERE asset_id=$1`, created.ID, plaintext); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), `UPDATE marketplace_asset_releases SET content=$2 WHERE asset_id=$1`, created.ID, plaintext); err != nil {
		t.Fatal(err)
	}
	if err = service.SetSecretCipher(t.Context(), cipher); err != nil {
		t.Fatal(err)
	}
	if err = service.SetSecretCipher(t.Context(), cipher); err != nil {
		t.Fatal(err)
	}
	assertEncrypted()
	repo, _ := assetlibrary.NewPostgresRepository(pool)
	reopened, _ := assetlibrary.New(repo)
	if err = reopened.SetSecretCipher(t.Context(), cipher); err != nil {
		t.Fatal(err)
	}
	loaded, err := reopened.GetForExecution(t.Context(), owner, created.ID)
	if err != nil || getOAuth(t, loaded.Releases[0].Content).ClientSecret != "pg-oauth-private" || loaded.LatestVersion != version || loaded.Releases[0].Digest != digest || loaded.Revision != revision {
		t.Fatalf("migration changed execution identity: %v", err)
	}
	view, err := reopened.Get(t.Context(), owner, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(view)
	if strings.Contains(string(raw), "pg-oauth-private") || strings.Contains(string(raw), assetlibrary.OAuthCipherPrefix) {
		t.Fatal("persisted OAuth secret escaped public projection")
	}
}
