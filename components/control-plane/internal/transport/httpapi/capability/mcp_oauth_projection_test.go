package capabilityhttp

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	modelgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
)

func TestMarketplaceOAuthSecretPublicCreateSaveAndGetNeverEcho(t *testing.T) {
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	cipher, err := modelgateway.NewAESKeyProvider("test", []byte("01234567890123456789012345678901"))
	if err != nil {
		t.Fatal(err)
	}
	if err = service.SetSecretCipher(t.Context(), cipher); err != nil {
		t.Fatal(err)
	}
	handler := New(Config{Marketplace: service})
	owner := iam.Principal{SubjectID: "alice", WorkspaceIDs: []string{"ws"}}
	content := `{"mcpServers":{"tools":{"url":"https://mcp.example.test","auth":{"type":"oauth","oauth":{"clientId":"app","clientSecret":"http-private","clientSecretAction":"replace"}}}}}`
	body := `{"kind":"mcp","name":"oauth-tools","displayName":"OAuth","workspaceId":"ws","scope":"workspace","content":` + content + `}`
	result := serveCapability(http.HandlerFunc(handler.marketplaceCreate), "POST", "/", body, owner, "key")
	if result.Code != 201 || strings.Contains(result.Body.String(), "http-private") || !strings.Contains(result.Body.String(), "clientSecretConfigured") {
		t.Fatalf("create leaked or failed: %d", result.Code)
	}
	invalid := strings.Replace(body, "http-private", "{{artifact.CLIENT_SECRET}}", 1)
	rejected := serveCapability(http.HandlerFunc(handler.marketplaceCreate), "POST", "/", invalid, owner, "invalid-create")
	if rejected.Code != 400 || strings.Contains(rejected.Body.String(), "CLIENT_SECRET") {
		t.Fatalf("literal/legacy confusion leaked or accepted: %d", rejected.Code)
	}
	var response struct {
		Data struct {
			ID       string `json:"id"`
			Revision uint64 `json:"revision"`
		} `json:"data"`
	}
	if err = json.Unmarshal(result.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	keep := strings.Replace(content, `"clientSecret":"http-private","clientSecretAction":"replace"`, `"clientSecretAction":"keep"`, 1)
	save, _ := json.Marshal(map[string]any{"assetId": response.Data.ID, "scope": "workspace", "content": json.RawMessage(keep), "expectedRevision": response.Data.Revision})
	result = serveCapability(http.HandlerFunc(handler.marketplaceSave), "POST", "/", string(save), owner, "key2")
	if result.Code != 200 || strings.Contains(result.Body.String(), "http-private") || strings.Contains(result.Body.String(), `"clientSecretAction"`) {
		t.Fatalf("save leaked or failed: %d", result.Code)
	}
	badSave, _ := json.Marshal(map[string]any{"assetId": response.Data.ID, "scope": "workspace", "content": json.RawMessage(strings.Replace(content, "http-private", "{{artifact.CLIENT_SECRET}}", 1)), "expectedRevision": response.Data.Revision + 1})
	rejected = serveCapability(http.HandlerFunc(handler.marketplaceSave), "POST", "/", string(badSave), owner, "invalid-save")
	if rejected.Code != 400 || strings.Contains(rejected.Body.String(), "CLIENT_SECRET") {
		t.Fatalf("reserved syntax save leaked or accepted: %d", rejected.Code)
	}
	result = serveCapability(http.HandlerFunc(handler.marketplaceGet), "GET", "/?assetId="+response.Data.ID, "", owner, "")
	if result.Code != 200 || strings.Contains(result.Body.String(), "http-private") {
		t.Fatalf("get leaked or failed: %d", result.Code)
	}
}
