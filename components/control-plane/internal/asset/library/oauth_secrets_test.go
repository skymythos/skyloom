package assetlibrary_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	gateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

func oauthContent(action, secret string) json.RawMessage {
	oauth := map[string]any{"clientId": "shared-client", "scopes": []string{"read"}}
	if action != "" {
		oauth["clientSecretAction"] = action
	}
	if secret != "" {
		oauth["clientSecret"] = secret
	}
	raw, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"tools": map[string]any{"url": "https://mcp.example.test", "auth": map[string]any{"type": "oauth", "oauth": oauth}}}})
	return raw
}
func oauthCipher(t *testing.T) assetlibrary.SecretCipher {
	t.Helper()
	cipher, err := gateway.NewAESKeyProvider("test", []byte("01234567890123456789012345678901"))
	if err != nil {
		t.Fatal(err)
	}
	return cipher
}
func getOAuth(t *testing.T, content json.RawMessage) api.OAuthConfig {
	t.Helper()
	var decoded assetlibrary.MCPContent
	if err := json.Unmarshal(content, &decoded); err != nil {
		t.Fatal(err)
	}
	return *decoded.MCPServers["tools"].Auth.OAuth
}
func TestOAuthSecretEncryptedPublicProjectionAndKeepLifecycle(t *testing.T) {
	repo := assetlibrarytest.NewMemoryRepository()
	service, _ := assetlibrary.New(repo)
	if err := service.SetSecretCipher(t.Context(), oauthCipher(t)); err != nil {
		t.Fatal(err)
	}
	owner := principal("author", "ws", iam.WorkspaceAdmin)
	created, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{SaveCurrent: true, Kind: assetlibrary.KindMCP, Name: "secret-tools", DisplayName: "Tools", Scope: assetlibrary.ScopePublic, WorkspaceID: "ws", Content: oauthContent("replace", "private-app-secret")})
	if err != nil {
		t.Fatal(err)
	}
	stored, err := repo.Get(t.Context(), created.ID)
	if err != nil {
		t.Fatal(err)
	}
	bytes, _ := json.Marshal(stored)
	if strings.Contains(string(bytes), "private-app-secret") || !strings.Contains(string(bytes), assetlibrary.OAuthCipherPrefix) {
		t.Fatal("plaintext OAuth secret at rest")
	}
	for _, reader := range []iam.Principal{owner, principal("reader", "other", iam.WorkspaceMember)} {
		view, err := service.Get(t.Context(), reader, created.ID)
		if err != nil {
			t.Fatal(err)
		}
		bytes, _ = json.Marshal(view)
		if strings.Contains(string(bytes), "private-app-secret") || strings.Contains(string(bytes), assetlibrary.OAuthCipherPrefix) || !strings.Contains(string(bytes), `"clientSecretConfigured":true`) {
			t.Fatal("public read exposed OAuth secret")
		}
		listed, err := service.List(t.Context(), reader, assetlibrary.ListRequest{Scope: assetlibrary.ScopePublic, Kind: assetlibrary.KindMCP})
		if err != nil {
			t.Fatal(err)
		}
		bytes, _ = json.Marshal(listed)
		if strings.Contains(string(bytes), "private-app-secret") || strings.Contains(string(bytes), assetlibrary.OAuthCipherPrefix) {
			t.Fatal("list exposed OAuth secret")
		}
	}
	keep, err := service.SaveDraft(t.Context(), owner, assetlibrary.SaveDraftRequest{SaveCurrent: true, AssetID: created.ID, Scope: assetlibrary.ScopePublic, Content: oauthContent("keep", ""), ExpectedRevision: created.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if getOAuth(t, keep.Draft.Content).ClientSecret != "private-app-secret" || keep.HasDraftChanges {
		t.Fatal("keep lost secret or left fake dirty state")
	}
	if _, err = service.SaveDraft(t.Context(), owner, assetlibrary.SaveDraftRequest{SaveCurrent: true, AssetID: created.ID, Scope: assetlibrary.ScopePublic, Content: []byte(strings.Replace(string(oauthContent("keep", "")), "shared-client", "other-client", 1)), ExpectedRevision: keep.Revision}); !errors.Is(err, assetlibrary.ErrInvalid) {
		t.Fatalf("cross-client keep accepted %v", err)
	}
	replaced, err := service.SaveDraft(t.Context(), owner, assetlibrary.SaveDraftRequest{SaveCurrent: true, AssetID: created.ID, Scope: assetlibrary.ScopePublic, Content: oauthContent("replace", assetlibrary.OAuthCipherPrefix+"literal-prefix-is-not-a-cipher"), ExpectedRevision: keep.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if getOAuth(t, replaced.Draft.Content).ClientSecret != assetlibrary.OAuthCipherPrefix+"literal-prefix-is-not-a-cipher" {
		t.Fatal("untrusted prefix interpreted as encrypted input")
	}
	cleared, err := service.SaveDraft(t.Context(), owner, assetlibrary.SaveDraftRequest{SaveCurrent: true, AssetID: created.ID, Scope: assetlibrary.ScopePublic, Content: oauthContent("clear", ""), ExpectedRevision: replaced.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if getOAuth(t, cleared.Draft.Content).ClientSecret != "" {
		t.Fatal("clear retained active secret")
	}
	raw, err := service.GetForExecution(t.Context(), owner, created.ID)
	if err != nil || getOAuth(t, raw.Releases[0].Content).ClientSecret != "private-app-secret" {
		t.Fatal("exact historical execution secret lost")
	}
}
func TestOAuthSecretCannotBeStoredWithoutCipherAndLegacyReferencesStillWork(t *testing.T) {
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	owner := principal("author", "ws", iam.WorkspaceAdmin)
	if _, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{WorkspaceID: "ws", Kind: assetlibrary.KindMCP, Name: "unciphered", DisplayName: "Tools", Content: oauthContent("replace", "private-app-secret")}); !errors.Is(err, assetlibrary.ErrSecretStorage) {
		t.Fatalf("plaintext fallback accepted: %v", err)
	}
	created, err := service.Create(t.Context(), owner, assetlibrary.CreateRequest{WorkspaceID: "ws", Kind: assetlibrary.KindMCP, Name: "legacy", DisplayName: "Legacy", Content: oauthContent("", "{{artifact.CLIENT_SECRET}}")})
	if err != nil {
		t.Fatal(err)
	}
	read, err := service.Get(t.Context(), owner, created.ID)
	if err != nil || getOAuth(t, read.Draft.Content).ClientSecret != "{{artifact.CLIENT_SECRET}}" {
		t.Fatal("legacy personal reference changed")
	}
}
func TestOAuthSecretEnvelopeBoundToAssetIdentity(t *testing.T) {
	cipher := oauthCipher(t)
	value := assetlibrary.Asset{ID: "one", Kind: assetlibrary.KindMCP, Draft: &assetlibrary.Draft{Content: oauthContent("", "private-app-secret")}}
	encrypted, err := assetlibrary.TransformAssetSecrets(t.Context(), value, cipher, true)
	if err != nil {
		t.Fatal(err)
	}
	encrypted.ID = "another"
	if _, err = assetlibrary.TransformAssetSecrets(t.Context(), encrypted, cipher, false); err == nil {
		t.Fatal("cross-asset ciphertext substitution accepted")
	}
}

func TestExplicitOAuthReplaceCannotBecomeLegacyReference(t *testing.T) {
	repo := assetlibrarytest.NewMemoryRepository()
	service, _ := assetlibrary.New(repo)
	if err := service.SetSecretCipher(t.Context(), oauthCipher(t)); err != nil {
		t.Fatal(err)
	}
	owner := principal("author", "ws", iam.WorkspaceAdmin)
	request := assetlibrary.CreateRequest{WorkspaceID: "ws", Kind: assetlibrary.KindMCP, Name: "reserved-oauth", DisplayName: "OAuth", Content: oauthContent("replace", "{{artifact.CLIENT_SECRET}}")}
	if _, err := service.Create(t.Context(), owner, request); !errors.Is(err, assetlibrary.ErrInvalid) {
		t.Fatalf("explicit literal reinterpreted as legacy reference: %v", err)
	}
	request.Content = oauthContent("replace", "original-private")
	created, err := service.Create(t.Context(), owner, request)
	if err != nil {
		t.Fatal(err)
	}
	before, err := repo.Get(t.Context(), created.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.SaveDraft(t.Context(), owner, assetlibrary.SaveDraftRequest{AssetID: created.ID, Scope: assetlibrary.ScopeWorkspace, ExpectedRevision: created.Revision, Content: oauthContent("replace", "{{artifact.CLIENT_SECRET}}")})
	if !errors.Is(err, assetlibrary.ErrInvalid) {
		t.Fatalf("save explicit reference accepted %v", err)
	}
	after, err := repo.Get(t.Context(), created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !assetlibrary.JSONBytesEqual(before.Draft.Content, after.Draft.Content) || after.Revision != before.Revision {
		t.Fatal("rejected replacement changed persisted secret")
	}
	view, err := service.Get(t.Context(), owner, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(view)
	if strings.Contains(string(raw), "original-private") || strings.Contains(string(raw), "CLIENT_SECRET") {
		t.Fatal("rejected reference escaped public projection")
	}
}
