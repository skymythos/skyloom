package runtimeadmin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

// 原始失败请求经真实 HTTP 解码和领域服务，验证显示名称、空闲策略及资源身份互不混用。
func TestCreateEnvironmentDisplayNameRoundTrip(t *testing.T) {
	for _, test := range []struct {
		name string
		want string
	}{
		{name: "Alex 的 CloudDev", want: "Alex 的 CloudDev"},
		{name: "  我的开发机  ", want: "我的开发机"},
		{name: "personal-dev_1.0", want: "personal-dev_1.0"},
		{name: strings.Repeat("开", 63), want: strings.Repeat("开", 63)},
		{name: "开发机 🚀", want: "开发机 🚀"},
		{name: ""},
		{name: "   "},
		{name: strings.Repeat("开", 64)},
		{name: "dev\nname"},
		{name: "dev\x00name"},
		{name: "dev\u2028name"},
		{name: "dev\u2029name"},
	} {
		t.Run(test.name, func(t *testing.T) {
			repository := &idlePolicyRepository{}
			provider := &displayNameProvider{}
			service, err := developmentenvironment.New(developmentenvironment.Config{
				Provider: provider, EnvironmentRepository: repository,
				InstallationID: "fusion-test", Image: "registry.example/development@sha256:" + strings.Repeat("a", 64),
			})
			if err != nil {
				t.Fatal(err)
			}
			handler := New(Services{DevelopmentEnvironments: service})
			payload, err := json.Marshal(map[string]any{"name": test.name, "size": "standard", "imageTemplateId": "ubuntu-24-04", "idleTimeoutMinutes": nil})
			if err != nil {
				t.Fatal(err)
			}
			created := httptest.NewRecorder()
			handler.ServeHTTP(created, authenticatedRequest(http.MethodPost, "/api/v1/development-environment/create", payload))
			if test.want == "" {
				if created.Code != http.StatusBadRequest || !strings.Contains(created.Body.String(), `"code":"development_environment.invalid"`) {
					t.Fatalf("invalid name: status=%d body=%s", created.Code, created.Body.String())
				}
				if repository.record.ID != "" || provider.claimName != "" || provider.spec.SandboxID != "" {
					t.Fatal("invalid name allocated persistent or runtime resources")
				}
				return
			}
			if created.Code != http.StatusCreated {
				t.Fatalf("status=%d, want 201: %s", created.Code, created.Body.String())
			}
			if repository.record.Name != test.want || repository.record.IdleTimeoutSeconds != nil {
				t.Fatal("display name or never-stop policy was not persisted")
			}
			if provider.spec.SandboxID != "dev-"+repository.record.ID || provider.claimName != "dev-pvc-"+repository.record.ID {
				t.Fatal("resource names must derive from generated identity, not display name")
			}
			read := httptest.NewRecorder()
			handler.ServeHTTP(read, authenticatedRequest(http.MethodGet, "/api/v1/development-environment/get", nil))
			if read.Code != http.StatusOK {
				t.Fatalf("get status=%d: %s", read.Code, read.Body.String())
			}
			for _, response := range []*httptest.ResponseRecorder{created, read} {
				var envelope struct {
					Data struct {
						Name string `json:"name"`
					} `json:"data"`
				}
				if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
					t.Fatal(err)
				}
				if envelope.Data.Name != test.want {
					t.Fatalf("name=%q, want %q", envelope.Data.Name, test.want)
				}
				assertIdlePolicyResponse(t, response, "null")
			}
		})
	}
}

type displayNameProvider struct {
	idlePolicyProvider
	claimName string
	spec      sandbox.SandboxSpec
}

func (p *displayNameProvider) EnsurePersistentWorkspace(ctx context.Context, workspace sandbox.PersistentWorkspace) (sandbox.PersistentWorkspaceStatus, error) {
	p.claimName = "dev-pvc-" + workspace.BootstrapEnvironmentID
	return p.idlePolicyProvider.EnsurePersistentWorkspace(ctx, workspace)
}

func (p *displayNameProvider) Create(ctx context.Context, spec sandbox.SandboxSpec) (sandbox.Handle, error) {
	p.spec = spec
	return p.idlePolicyProvider.Create(ctx, spec)
}
