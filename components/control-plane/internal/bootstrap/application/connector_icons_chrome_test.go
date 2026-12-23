package application

import (
	"context"
	"encoding/json"
	"net"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// TestConnectorIconsChromeEndToEnd 复用生产装配、真实数据库和独立 Chrome；仅未使用的 Sandbox/S3 为既有冒烟替身。
func TestConnectorIconsChromeEndToEnd(t *testing.T) {
	if os.Getenv("FUSION_CONNECTOR_ICONS_CHROME") != "1" {
		t.Skip("set FUSION_CONNECTOR_ICONS_CHROME=1 with PostgreSQL, Gateway, Chrome and playwright-core")
	}
	gatewayURL, gatewayToken := os.Getenv("FUSION_MCP_GATEWAY_URL"), os.Getenv("FUSION_MCP_GATEWAY_TOKEN")
	webDir := os.Getenv("FUSION_CONNECTOR_ICONS_WEB_DIR")
	setSmokeEnvironment(t)
	t.Setenv("FUSION_MCP_GATEWAY_URL", gatewayURL)
	t.Setenv("FUSION_MCP_GATEWAY_TOKEN", gatewayToken)
	t.Setenv("FUSION_MCP_ALLOW_PLAINTEXT", "true")
	server := connectorIconsChromeServer(t)
	t.Setenv("FUSION_PUBLIC_BASE_URL", "http://"+server.Listener.Addr().String())
	stack := smokeWorkforce(t)
	root, err := filepath.Abs("../../../../..")
	if err != nil {
		t.Fatal(err)
	}
	if webDir == "" {
		webDir = filepath.Join(root, "components/console/web/dist")
	}
	stack.rt.foundation.opts.WebDir = webDir
	layer, err := assembleHTTP(stack.life, stack.mux, stack.rt, stack.c)
	if err != nil {
		t.Fatal(err)
	}
	server.Config.Handler = layer.servers.console.Handler
	server.Start()
	config := connectorIconsChromeConfig(t, stack, server.URL)
	path := filepath.Join(t.TempDir(), "config.json")
	if err = os.WriteFile(path, config, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	command := exec.CommandContext(ctx, "node", filepath.Join(root, "scripts/local-verify/accept/connector-icons.mjs"), path)
	command.Stdout, command.Stderr = os.Stdout, os.Stderr
	if err = command.Run(); err != nil {
		t.Fatal("Chrome Connector journey failed", err)
	}
}

func connectorIconsChromeServer(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewUnstartedServer(nil)
	if address := os.Getenv("FUSION_CONNECTOR_ICONS_LISTEN"); address != "" {
		if err := server.Listener.Close(); err != nil {
			t.Fatal(err)
		}
		listener, err := net.Listen("tcp", address)
		if err != nil {
			t.Fatal(err)
		}
		server.Listener = listener
	}
	t.Cleanup(server.Close)
	return server
}

func connectorIconsChromeConfig(t *testing.T, stack *smokeStack, baseURL string) []byte {
	t.Helper()
	identities := stack.rt.foundation.identity.service
	const email, password = "connector-icons@fusion-local.test", "connector-icons-local-test-password"
	user, err := identities.Bootstrap(t.Context(), iam.BootstrapInput{Email: email, DisplayName: "Connector Icons Test", Password: password, OrganizationName: "Connector Icons Test", OrganizationSlug: "connector-icons-test"})
	if err != nil {
		t.Fatal(err)
	}
	principal, err := identities.ResolveActivePrincipal(t.Context(), user.ID)
	if err != nil || len(principal.WorkspaceIDs) == 0 {
		t.Fatal("bootstrap workspace missing", err)
	}
	for index, action := range []string{"complete-setup", "dismiss-tour"} {
		if _, err = identities.SaveAccountOnboarding(t.Context(), principal, iam.SaveAccountOnboardingInput{Action: action, ExpectedRevision: uint64(index)}); err != nil {
			t.Fatal(err)
		}
	}
	config, err := json.Marshal(map[string]string{"baseURL": baseURL, "workspaceId": principal.WorkspaceIDs[0], "email": email, "password": password})
	if err != nil {
		t.Fatal(err)
	}
	return config
}
