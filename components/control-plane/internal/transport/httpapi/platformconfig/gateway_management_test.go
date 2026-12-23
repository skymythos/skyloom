package platformconfighttp

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

func TestGatewayHTTPEmptyCreateDisableAndCASDelete(t *testing.T) {
	registry, err := llmgateway.New(llmgateway.Config{Path: filepath.Join(t.TempDir(), "gateway.json"), EncryptionKey: []byte("0123456789abcdef0123456789abcdef")})
	if err != nil {
		t.Fatal(err)
	}
	handler := New(Config{LLMGateways: registry})
	admin := iam.Principal{SubjectID: "admin", PlatformRole: iam.PlatformRoleAdmin}
	create := `{"gateway":{"id":"empty","name":"Empty","baseUrl":"https://gateway.example","models":[]},"expectedRevision":0}`
	result := serve(handler, http.MethodPost, "/api/v1/llm-gateway/save", create, admin, "create-empty")
	assertEnvelope(t, result, http.StatusCreated, "ok")
	if !strings.Contains(result.Body.String(), `"enabled":true`) || !strings.Contains(result.Body.String(), `"models":[]`) {
		t.Fatalf("default enabled empty gateway projection: %s", result.Body.String())
	}
	disable := `{"gateway":{"id":"empty","name":"Empty","baseUrl":"https://gateway.example","enabled":false,"models":[]},"expectedRevision":1}`
	result = serve(handler, http.MethodPost, "/api/v1/llm-gateway/save", disable, admin, "disable-empty")
	assertEnvelope(t, result, http.StatusOK, "ok")
	if !strings.Contains(result.Body.String(), `"enabled":false`) {
		t.Fatalf("enabled false lost at HTTP boundary: %s", result.Body.String())
	}
	stale := `{"gatewayId":"empty","expectedRevision":1}`
	assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/llm-gateway/delete", stale, admin, "stale-delete"), http.StatusConflict, "gateway.revision_conflict")
	valid := `{"gatewayId":"empty","expectedRevision":2}`
	assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/llm-gateway/delete", valid, admin, "delete-empty"), http.StatusOK, "ok")
	assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/llm-gateway/get?id=empty", "", admin, ""), http.StatusNotFound, "gateway.not_found")
}
