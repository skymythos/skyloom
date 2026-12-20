package application

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

// TestContext7ChromeEndToEnd 显式启用后访问真实 Context7；普通测试不消耗公共额度。
// 复用生产装配、真实登录/数据库/Gateway，仅未使用的 Sandbox 和 S3 使用既有冒烟替身。
func TestContext7ChromeEndToEnd(t *testing.T) {
	if os.Getenv("FUSION_CONTEXT7_CHROME") != "1" {
		t.Skip("set FUSION_CONTEXT7_CHROME=1 and configure the real Gateway, Chrome and playwright-core")
	}
	gatewayURL, gatewayToken := os.Getenv("FUSION_MCP_GATEWAY_URL"), os.Getenv("FUSION_MCP_GATEWAY_TOKEN")
	if gatewayURL == "" || gatewayToken == "" || os.Getenv("FUSION_CHROME") == "" || os.Getenv("FUSION_PLAYWRIGHT_MODULE") == "" {
		t.Fatal("real Gateway, FUSION_CHROME and FUSION_PLAYWRIGHT_MODULE are required")
	}
	setSmokeEnvironment(t)
	t.Setenv("FUSION_MCP_GATEWAY_URL", gatewayURL)
	t.Setenv("FUSION_MCP_GATEWAY_TOKEN", gatewayToken)
	server := httptest.NewUnstartedServer(nil)
	t.Cleanup(server.Close)
	t.Setenv("FUSION_PUBLIC_BASE_URL", "http://"+server.Listener.Addr().String())
	stack := smokeWorkforce(t)
	root, err := filepath.Abs("../../../../..")
	if err != nil {
		t.Fatal(err)
	}
	stack.rt.foundation.opts.WebDir = filepath.Join(root, "components/console/web/dist")
	layer, err := assembleHTTP(stack.life, stack.mux, stack.rt, stack.c)
	if err != nil {
		t.Fatal(err)
	}
	server.Config.Handler = layer.servers.console.Handler
	server.Start()
	config := context7ChromeConfig(t, stack, server.URL)
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, config, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	command := exec.CommandContext(ctx, "node", filepath.Join(root, "scripts/local-verify/accept/context7.mjs"), path)
	command.Stdout, command.Stderr = os.Stdout, os.Stderr
	if err := command.Run(); err != nil {
		t.Fatal("Chrome Context7 journey failed", err)
	}
}

func context7ChromeConfig(t *testing.T, stack *smokeStack, baseURL string) []byte {
	t.Helper()
	identities := stack.rt.foundation.identity.service
	const email, password = "context7@fusion-local.test", "context7-local-test-password"
	user, err := identities.Bootstrap(t.Context(), iam.BootstrapInput{Email: email, DisplayName: "Context7 Test", Password: password, OrganizationName: "Context7 Test", OrganizationSlug: "context7-test"})
	if err != nil {
		t.Fatal(err)
	}
	principal, err := identities.ResolveActivePrincipal(t.Context(), user.ID)
	if err != nil || len(principal.WorkspaceIDs) == 0 {
		t.Fatal("bootstrap workspace missing", err)
	}
	for index, action := range []string{"complete-setup", "dismiss-tour"} {
		if _, err := identities.SaveAccountOnboarding(t.Context(), principal, iam.SaveAccountOnboardingInput{Action: action, ExpectedRevision: uint64(index)}); err != nil {
			t.Fatal(err)
		}
	}
	workspaceID, assetID := principal.WorkspaceIDs[0], officialMCPID("context7")
	selection := &artifactruntime.Selection{EnvironmentID: "default", Artifacts: []artifactruntime.Binding{{Kind: "mcp", ID: assetID, Version: "1.0.0", TemplateVersion: "1.0.0"}}}
	payload, err := stack.rt.services.marketplace.EnvironmentConfig.ResolveRuntime(t.Context(), principal, workspaceID, "context7-chrome", selection)
	if err != nil || len(payload.Configurations) != 1 || !payload.Configurations[0].MCPGateway {
		t.Fatal("real runtime Gateway materialization failed", err)
	}
	config, err := json.Marshal(map[string]any{"baseURL": baseURL, "workspaceId": workspaceID, "assetId": assetID, "email": email, "password": password, "runtime": json.RawMessage(payload.Configurations[0].Content)})
	if err != nil {
		t.Fatal(err)
	}
	return config
}
