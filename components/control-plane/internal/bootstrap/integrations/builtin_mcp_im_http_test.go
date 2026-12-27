package integrations

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

func TestBuiltinMCPIMHandlerAuthAndValidation(t *testing.T) {
	t.Parallel()
	const token = "0123456789abcdef0123456789abcdef"
	h := BuiltinMCPIMHandler(BuiltinMCPIMConfig{
		Assets: &assetlibrary.Service{},
		Token:  token,
		ResolveUser: func(context.Context, string) (identity.Principal, error) {
			return identity.Principal{SubjectID: "u-1", WorkspaceIDs: []string{"ws-1"}}, nil
		},
	})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, api.BuiltinEnterpriseIMPath, bytes.NewReader([]byte(`{}`)))
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without bearer, got %d", rec.Code)
	}
	body, _ := json.Marshal(api.BuiltinIMRequest{
		Provider: "slack", AssetID: "wrong-id", OwnerUserID: "u-1", WorkspaceID: "ws-1", ToolName: api.ToolSlackListFiles,
	})
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, api.BuiltinEnterpriseIMPath, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for wrong assetId, got %d", rec.Code)
	}
}

func TestOfficialMCPsIncludeAllEnterpriseIMs(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{}
	for _, item := range OfficialMCPs() {
		seen[item.Name] = true
	}
	for _, name := range []string{"lark", "slack", "dingtalk", "wecom"} {
		if !seen[name] {
			t.Fatalf("missing official MCP preset %q", name)
		}
	}
}
