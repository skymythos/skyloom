package diagnostics

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/identity"
)

// TestRealRuntimeBootstrap 验证真实 Runtime 的公开引导证明、固定根安装与控制面 mTLS 相互兼容。
// HTTP 只交换 CSR/证明/公开证书，模型配置仅在 Runtime 验证控制面客户端身份后到达执行器。
func TestRealRuntimeBootstrap(t *testing.T) {
	service, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	identity := sandboxidentity.Identity{Kind: "development", ID: "sandbox-1", Generation: 7}
	root, key, err := service.Provision(identity)
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := sandboxidentity.NewRuntime(identity, root, key)
	if err != nil {
		t.Fatal(err)
	}
	management := httptest.NewServer(runtime.Handler())
	defer management.Close()
	protocol := sandboxdiagnostic.NewHandler(sandboxdiagnostic.ExecutorFunc(func(_ context.Context, request sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
		if request.Model == nil || request.Model.APIKey != "model-secret" {
			return sandboxdiagnostic.Report{}, errors.New("model was not transported")
		}
		return sandboxdiagnostic.Report{Text: "real runtime diagnosed"}, nil
	}), func(context.Context, sandboxdiagnostic.Request) error { return nil })
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !runtime.AuthorizeDiagnostic(r) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		identity, err := sandboxidentity.CertificateIdentity(r.TLS.PeerCertificates[0])
		if err != nil || identity.ID != "fusion" {
			http.Error(w, "wrong control-plane identity", http.StatusForbidden)
			return
		}
		protocol.ServeHTTP(w, r)
	}))
	server.TLS = runtime.TLSConfig()
	server.StartTLS()
	defer server.Close()
	address, _ := url.Parse(management.URL + sandboxidentity.BootstrapPath)
	if err := service.bootstrap(t.Context(), address, net.ParseIP("127.0.0.1"), identity, ""); err != nil {
		t.Fatal(err)
	}
	report, err := service.invoke(t.Context(), server.URL, identity, fixtureRequest())
	if err != nil || report.Text != "real runtime diagnosed" {
		t.Fatalf("report=%+v err=%v", report, err)
	}
}
