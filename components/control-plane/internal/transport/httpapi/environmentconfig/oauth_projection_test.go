package environmentconfighttp

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	ec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	sandboxprofiletest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxprofiletest"
)

func TestEnvironmentPublicTemplateAndPreviewHideOAuthSecret(t *testing.T) {
	raw := json.RawMessage(`{"mcpServers":{"tools":{"auth":{"type":"oauth","oauth":{"clientId":"app","clientSecret":"do-not-expose"}}}}}`)
	for _, input := range []any{ec.Template{Content: raw}, ec.Release{Content: raw}, []ec.Release{{Content: raw}}, ec.Preview{RenderedContent: raw}} {
		recorder := httptest.NewRecorder()
		New(nil).write(recorder, httptest.NewRequest("GET", "/", nil), input, nil)
		if strings.Contains(recorder.Body.String(), "do-not-expose") || !strings.Contains(recorder.Body.String(), "clientSecretConfigured") {
			t.Fatalf("unsafe public projection %T", input)
		}
	}
	value := publicSnapshot(ec.UseSnapshot{MaskedRenderedContent: raw})
	if strings.Contains(string(value.RenderedContent), "do-not-expose") {
		t.Fatal("snapshot projection exposed OAuth client secret")
	}
}

func TestGenericMCPTemplateCannotStoreLiteralOAuthClientSecret(t *testing.T) {
	repository := sandboxprofiletest.NewMemoryRepository()
	service, err := ec.New(repository, cipher{}, authorizer{})
	if err != nil {
		t.Fatal(err)
	}
	handler := New(service)
	raw := `{"mcpServers":{"tools":{"url":"https://mcp.example.test","auth":{"type":"oauth","oauth":{"clientId":"app","clientSecret":"template-private"}}}}}`
	command := `{"artifactKind":"mcp","artifactId":"tools","artifactVersion":"1","content":` + raw + `,"platformKeys":[],"ownKeys":[],"expectedRevision":0}`
	result := serve(t, handler, "POST", "artifact-template/save", command)
	if result.Code != 400 || strings.Contains(result.Body.String(), "template-private") {
		t.Fatalf("generic create stored literal secret: %d", result.Code)
	}
	legacy := strings.Replace(command, `"clientSecret":"template-private"`, `"clientSecret":"{{artifact.CLIENT_SECRET}}"`, 1)
	legacy = strings.Replace(legacy, `"ownKeys":[]`, `"ownKeys":["CLIENT_SECRET"]`, 1)
	result = serve(t, handler, "POST", "artifact-template/save", legacy)
	if result.Code != 200 {
		t.Fatalf("legacy reference rejected: %d", result.Code)
	}
	update := strings.Replace(command, `"expectedRevision":0`, `"expectedRevision":1`, 1)
	result = serve(t, handler, "POST", "artifact-template/save", update)
	if result.Code != 400 {
		t.Fatalf("generic update stored literal secret: %d", result.Code)
	}
	// Preserve pre-existing legacy data and revision; only its public projection is masked.
	old := ec.Template{Artifact: ec.ArtifactRef{Kind: ec.ArtifactMCP, ID: "older", Version: "1"}, Content: json.RawMessage(raw), Revision: 1}
	if _, err = repository.SaveTemplate(t.Context(), old, 0); err != nil {
		t.Fatal(err)
	}
	result = serve(t, handler, "GET", "artifact-template?artifactKind=mcp&artifactId=older&artifactVersion=1", "")
	if result.Code != 200 || strings.Contains(result.Body.String(), "template-private") || !strings.Contains(result.Body.String(), "clientSecretConfigured") {
		t.Fatalf("legacy literal leaked: %d", result.Code)
	}
	result = serve(t, handler, "POST", "publish", `{"artifactKind":"mcp","artifactId":"older","artifactVersion":"1","version":"1.0.0","expectedRevision":1}`)
	if result.Code != 400 {
		t.Fatalf("legacy literal republished into plaintext: %d", result.Code)
	}
	stored, err := repository.GetTemplate(t.Context(), old.Artifact)
	if err != nil || stored.Revision != 1 || string(stored.Content) != raw {
		t.Fatal("legacy template was silently changed")
	}
}
