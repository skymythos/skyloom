package application

import (
	"context"
	"errors"
	"maps"
	"testing"

	customconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/custom"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	projectknowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/project"
)

func connectorsTestEnv(t *testing.T) {
	t.Helper()
	for _, name := range []string{"FUSION_LARK_APP_ID", "FUSION_LARK_APP_SECRET", "FUSION_PUBLIC_BASE_URL", "FUSION_LARK_TENANT_ID", "FUSION_LARK_API_BASE_URL", "FUSION_LARK_AUTHORIZATION_URL", "FUSION_LARK_LONG_CONNECTION_ENABLED", "FUSION_LARK_AUTO_PROVISION"} {
		t.Setenv(name, "")
	}
}

func newConnectorsTestDeps(t *testing.T) connectorsDeps {
	t.Helper()
	pool := moduleTestPool(t)
	ctx := context.Background()
	identityRepository := identity.NewPostgresRepository(pool)
	enterpriseRepository, err := enterpriseconnector.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	customRepository, err := customconnector.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	projectRepository, err := projectknowledge.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	baseRepository, err := knowledge.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	for _, migrate := range []func(context.Context) error{identityRepository.Migrate, projectRepository.Migrate, baseRepository.Migrate, enterpriseRepository.Migrate, customRepository.Migrate} {
		if err = migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	projects, err := projectknowledge.New(projectRepository)
	if err != nil {
		t.Fatal(err)
	}
	return connectorsDeps{pool: pool, identity: identity.NewService(identityRepository), enterpriseRepo: enterpriseRepository, customRepo: customRepository, keyProvider: moduleTestKeyProvider(t), projects: projects}
}

func TestBuildConnectorsWithoutLarkConfiguration(t *testing.T) {
	connectorsTestEnv(t)
	module, err := buildConnectors(newConnectorsTestDeps(t))
	if err != nil {
		t.Fatal(err)
	}
	if module.enterprise == nil || module.custom == nil || module.documentSyncSched == nil || module.larkConfigSignal == nil {
		t.Fatalf("module = %+v", module)
	}
	if module.enterpriseHTTP.Service == nil || module.documentSyncHTTP.Repository == nil {
		t.Fatalf("http handlers not wired: %+v", module)
	}
}

func TestBuildConnectorsSkipsDocumentSyncMigrationForUpgradeOperation(t *testing.T) {
	connectorsTestEnv(t)
	deps := newConnectorsTestDeps(t)
	deps.skipMigrations = true
	if _, err := buildConnectors(deps); err != nil {
		t.Fatal(err)
	}
}

func TestBuildConnectorsRequiresIdentityForLark(t *testing.T) {
	connectorsTestEnv(t)
	t.Setenv("FUSION_LARK_APP_SECRET", "secret")
	deps := newConnectorsTestDeps(t)
	deps.identity = nil
	_, err := buildConnectors(deps)
	requireStartupFailure(t, err, 1, "configure Lark connector")
}

func TestBuildConnectorsWithoutIdentitySkipsEnterprise(t *testing.T) {
	connectorsTestEnv(t)
	deps := newConnectorsTestDeps(t)
	deps.enterpriseRepo = nil
	module, err := buildConnectors(deps)
	if err != nil {
		t.Fatal(err)
	}
	if module.enterprise != nil || module.documentSyncSched != nil || module.custom == nil {
		t.Fatalf("module = %+v", module)
	}
}

func TestBuildConnectorsReportsFailures(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(t *testing.T, deps *connectorsDeps)
		message string
	}{
		{"enterprise service", func(_ *testing.T, deps *connectorsDeps) { deps.pool.Close() }, "open enterprise connector service"},
		{"lark settings partial", func(t *testing.T, _ *connectorsDeps) { t.Setenv("FUSION_LARK_APP_ID", "app") }, "bootstrap Lark connector"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			connectorsTestEnv(t)
			deps := newConnectorsTestDeps(t)
			tc.mutate(t, &deps)
			_, err := buildConnectors(deps)
			requireStartupFailure(t, err, 1, tc.message)
		})
	}
}

type larkBootstrapRecorder struct {
	enterpriseconnector.Service
	request enterpriseconnector.BootstrapProviderConfigRequest
	created bool
	err     error
}

func (r *larkBootstrapRecorder) BootstrapProviderConfig(_ context.Context, request enterpriseconnector.BootstrapProviderConfigRequest) (enterpriseconnector.ProviderConfig, bool, error) {
	r.request = request
	return request.Config, r.created, r.err
}

func TestBootstrapLarkConnector(t *testing.T) {
	tests := []struct {
		name         string
		env          map[string]string
		recorder     larkBootstrapRecorder
		wantErr      string
		wantCall     bool
		wantProvider string
	}{
		{name: "not configured"},
		{name: "partial configuration", env: map[string]string{"FUSION_LARK_APP_ID": "app"}, wantErr: "bootstrap Lark connector"},
		{name: "feishu created", env: larkEnv(nil), recorder: larkBootstrapRecorder{created: true}, wantCall: true, wantProvider: "feishu"},
		{name: "lark region by api base", env: larkEnv(map[string]string{"FUSION_LARK_API_BASE_URL": "https://open.larksuite.com"}), wantCall: true, wantProvider: "lark"},
		{name: "lark region by authorization url", env: larkEnv(map[string]string{"FUSION_LARK_AUTHORIZATION_URL": "https://accounts.LarkSuite.com/x"}), wantCall: true, wantProvider: "lark"},
		{name: "credentials rejected continues", env: larkEnv(nil), recorder: larkBootstrapRecorder{err: enterpriseconnector.ErrCredentialsRejected}, wantCall: true, wantProvider: "feishu"},
		{name: "provider unavailable continues", env: larkEnv(nil), recorder: larkBootstrapRecorder{err: enterpriseconnector.ErrProviderUnavailable}, wantCall: true, wantProvider: "feishu"},
		{name: "other error stops", env: larkEnv(nil), recorder: larkBootstrapRecorder{err: errors.New("database down")}, wantErr: "bootstrap Lark connector", wantCall: true, wantProvider: "feishu"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			connectorsTestEnv(t)
			for name, value := range tc.env {
				t.Setenv(name, value)
			}
			recorder := tc.recorder
			err := bootstrapLarkConnector(t.Context(), &recorder)
			if tc.wantErr == "" && err != nil {
				t.Fatal(err)
			}
			if tc.wantErr != "" {
				requireStartupFailure(t, err, 1, tc.wantErr)
			}
			if called := recorder.request.UpdatedBy != ""; called != tc.wantCall {
				t.Fatalf("bootstrap called = %v, want %v", called, tc.wantCall)
			}
			if tc.wantCall && recorder.request.Config.ID != tc.wantProvider {
				t.Fatalf("provider = %q, want %q", recorder.request.Config.ID, tc.wantProvider)
			}
		})
	}
}

func TestBootstrapLarkConnectorDefersUntilConsoleConfigured(t *testing.T) {
	connectorsTestEnv(t)
	t.Setenv("FUSION_LARK_APP_ID", "app")
	t.Setenv("FUSION_LARK_APP_SECRET", "secret")
	recorder := &larkBootstrapRecorder{}
	base := ""
	resolver := func(context.Context) (string, error) { return base, nil }
	if err := bootstrapLarkConnector(t.Context(), recorder, resolver); err != nil || recorder.request.UpdatedBy != "" {
		t.Fatalf("unconfigured bootstrap: %v", err)
	}
	base = "https://console.example"
	if err := bootstrapLarkConnector(t.Context(), recorder, resolver); err != nil || recorder.request.Config.PublicBaseURL != base {
		t.Fatalf("configured bootstrap: %v", err)
	}
}

func larkEnv(extra map[string]string) map[string]string {
	env := map[string]string{"FUSION_LARK_APP_ID": "app", "FUSION_LARK_APP_SECRET": "secret", "FUSION_PUBLIC_BASE_URL": "https://console.example.test/"}
	maps.Copy(env, extra)
	return env
}

func TestBootstrapLarkConnectorUsesEnvironmentValues(t *testing.T) {
	connectorsTestEnv(t)
	for name, value := range larkEnv(map[string]string{"FUSION_LARK_TENANT_ID": "tenant-1", "FUSION_LARK_LONG_CONNECTION_ENABLED": "true", "FUSION_LARK_AUTO_PROVISION": "true"}) {
		t.Setenv(name, value)
	}
	recorder := &larkBootstrapRecorder{}
	if err := bootstrapLarkConnector(t.Context(), recorder); err != nil {
		t.Fatal(err)
	}
	config := recorder.request.Config
	if config.AppID != "app" || config.ExternalTenantID != "tenant-1" || config.PublicBaseURL != "https://console.example.test" || !config.MessageEnabled || !config.AutoProvision || recorder.request.AppSecret != "secret" {
		t.Fatalf("config = %+v", recorder.request)
	}
}
