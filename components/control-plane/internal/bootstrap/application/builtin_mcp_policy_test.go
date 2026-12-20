package application

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	appassistant "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/assistant"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

func openBuiltinPoliciesForTest(t *testing.T, assets *assetlibrary.Service) {
	t.Helper()
	admin := iam.Principal{SubjectID: "policy-test-admin", PlatformRole: iam.PlatformRoleAdmin}
	views, err := assets.ListBuiltinMCPPolicies(t.Context(), admin)
	if err != nil {
		t.Fatal(err)
	}
	for _, view := range views {
		if _, err = assets.SaveBuiltinMCPPolicy(t.Context(), admin, assetlibrary.SaveBuiltinMCPPolicyRequest{AssetID: view.AssetID, Enabled: true, ExpectedRevision: view.Revision}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBuiltinAgentPolicyKeepsPlatformToolsAvailable(t *testing.T) {
	t.Parallel()
	assets, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	if err := assets.SetBuiltinMCPs(officialMCPs()); err != nil {
		t.Fatal(err)
	}
	store := assetlibrary.NewMemoryBuiltinMCPPolicyStore()
	if err := assets.UseBuiltinMCPPolicyStore(store); err != nil {
		t.Fatal(err)
	}
	policy := appassistant.NewBuiltinAgentToolPolicy(assets)
	assertPlatformAgentTools(t, policy)
	for i, legacy := range []assetlibrary.BuiltinMCPPolicy{
		{Enabled: false}, {Enabled: true, AllowedTools: []string{}},
		{Enabled: true, AllowedTools: []string{"resolve-library-id"}},
	} {
		legacy.AssetID, legacy.Revision = officialMCPID("context7"), uint64(i+1)
		if _, err := store.SaveBuiltinMCPPolicy(t.Context(), legacy, uint64(i)); err != nil {
			t.Fatal(err)
		}
		assertPlatformAgentTools(t, policy)
	}
}

func assertPlatformAgentTools(t *testing.T, policy appassistant.BuiltinAgentToolPolicy) {
	t.Helper()
	for _, name := range []string{"workspace_tasks__v1", "assistant_task_logs__v1", "knowledge_recall__v1", "knowledge_usage_report__v1", "knowledge_document_publish__v1", "knowledge_document_save__v1", "project_lookup__v1", "unrelated__v1"} {
		if allowed, err := policy.AllowTool(t.Context(), name); err != nil || !allowed {
			t.Fatal("平台内置工具不可用", name, allowed, err)
		}
	}
	for _, kind := range []string{"task", "knowledge_base"} {
		if err := appassistant.AuthorizeResourcePolicy(t.Context(), policy, kind); err != nil {
			t.Fatal("平台页面诊断不可用", kind, err)
		}
	}
}

func TestBuiltinPolicyInternalEndpointUsesLatestPolicyAndServiceIdentity(t *testing.T) {
	t.Parallel()
	assets, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	if err := assets.SetBuiltinMCPs(officialMCPs()); err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("t", 32)
	handler := builtinMCPPolicyHandler(assets, token, nil)
	request := func(body, auth string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, api.BuiltinPolicyPath, strings.NewReader(body))
		r.Header.Set("Authorization", auth)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	body := `{"assetId":"` + officialMCPID("context7") + `"}`
	if w := request(body, "Bearer user-token"); w.Code != http.StatusUnauthorized {
		t.Fatal(w.Code)
	}
	if w := request(body+`{}`, "Bearer "+token); w.Code != http.StatusBadRequest {
		t.Fatal(w.Code)
	}
	w := request(body, "Bearer "+token)
	var value api.BuiltinPolicy
	if err := json.Unmarshal(w.Body.Bytes(), &value); err != nil || w.Code != 200 || !value.Builtin || value.Enabled || !strings.Contains(w.Body.String(), `"allowedTools":null`) {
		t.Fatal(w.Code, w.Body, err)
	}
	openBuiltinPoliciesForTest(t, assets)
	w = request(body, "Bearer "+token)
	if err := json.Unmarshal(w.Body.Bytes(), &value); err != nil || !value.Enabled {
		t.Fatal(w.Body, err)
	}
	if w = request(`{"assetId":"unknown"}`, "Bearer "+token); w.Code == http.StatusOK {
		t.Fatal("unknown identity treated as unrestricted")
	}
	if err := appassistant.AuthorizeResourcePolicy(context.Background(), nil, "task"); err != nil {
		t.Fatal(err)
	}
}
