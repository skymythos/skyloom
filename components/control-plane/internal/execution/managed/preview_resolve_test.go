package managed

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
)

func TestPreviewResolveFindsAccessTokenAcrossMultipleClusters(t *testing.T) {
	t.Parallel()

	pool, err := e2bpool.NewPool(
		e2bpool.ClusterConfig{
			ClusterID:       "e2b-automation-pool",
			Role:            e2bpool.RoleAutomation,
			DefaultTemplate: "fusion-automation-e2b",
			ClientConfig: e2bclient.Config{
				APIURL:        "http://sandbox-manager.sandbox-system.svc.cluster.local:8080",
				SandboxDomain: "e2b.local",
				DataProxyAddr: "sandbox-gateway.sandbox-system.svc.cluster.local:7788",
				DataScheme:    "http",
			},
		},
		e2bpool.ClusterConfig{
			ClusterID:       "e2b-task-pool",
			Role:            e2bpool.RoleTask,
			DefaultTemplate: "fusion-task-e2b",
			ClientConfig: e2bclient.Config{
				APIURL:        "http://sandbox-manager.sandbox-system.svc.cluster.local:8080",
				SandboxDomain: "e2b.local",
				DataProxyAddr: "sandbox-gateway.sandbox-system.svc.cluster.local:7788",
				DataScheme:    "http",
			},
		},
	)
	if err != nil {
		t.Fatalf("NewPool() error = %v", err)
	}
	pool.RememberSandbox(context.Background(), "e2b-task-pool", e2bclient.Sandbox{
		SandboxID:       "sbx-task-1",
		Domain:          "sandbox-manager.sandbox-system.svc.cluster.local:8080",
		EnvdAccessToken: "real-openkruise-envd-token",
	})

	const internalToken = "0123456789abcdef0123456789abcdef"
	handler, err := NewPreviewResolveHandler(pool, internalToken)
	if err != nil {
		t.Fatalf("NewPreviewResolveHandler() error = %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, InternalPreviewResolvePath+"?sandboxId=sbx-task-1&port=3000", nil)
	req.Header.Set("Authorization", "Bearer "+internalToken)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var got PreviewResolveResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got.UpstreamURL != "http://sandbox-gateway.sandbox-system.svc.cluster.local:7788" {
		t.Fatalf("UpstreamURL = %q", got.UpstreamURL)
	}
	if got.Headers["X-Access-Token"] != "real-openkruise-envd-token" {
		t.Fatalf("X-Access-Token = %q, want real-openkruise-envd-token", got.Headers["X-Access-Token"])
	}
	if got.Headers["Host"] != "3000-sbx-task-1.sandbox-manager.sandbox-system.svc.cluster.local:8080" {
		t.Fatalf("Host = %q", got.Headers["Host"])
	}
	if got.Headers["E2b-Sandbox-Id"] != "sbx-task-1" || got.Headers["E2b-Sandbox-Port"] != "3000" {
		t.Fatalf("sandbox routing headers = %#v", got.Headers)
	}
}

func TestPreviewResolveRejectsEnvdPortAndUnauthorized(t *testing.T) {
	t.Parallel()

	pool, err := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID: "e2b-task-pool",
		ClientConfig: e2bclient.Config{
			APIURL:        "http://sandbox-manager.sandbox-system.svc.cluster.local:8080",
			SandboxDomain: "e2b.local",
			DataProxyAddr: "sandbox-gateway.sandbox-system.svc.cluster.local:7788",
			DataScheme:    "http",
		},
	})
	if err != nil {
		t.Fatalf("NewPool() error = %v", err)
	}
	const internalToken = "0123456789abcdef0123456789abcdef"
	handler, err := NewPreviewResolveHandler(pool, internalToken)
	if err != nil {
		t.Fatalf("NewPreviewResolveHandler() error = %v", err)
	}

	unauthReq := httptest.NewRequest(http.MethodGet, InternalPreviewResolvePath+"?sandboxId=sbx-1&port=3000", nil)
	unauthRec := httptest.NewRecorder()
	handler.ServeHTTP(unauthRec, unauthReq)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth status = %d, want 401", unauthRec.Code)
	}

	envdReq := httptest.NewRequest(http.MethodGet, InternalPreviewResolvePath+"?sandboxId=sbx-1&port=49983", nil)
	envdReq.Header.Set("Authorization", "Bearer "+internalToken)
	envdRec := httptest.NewRecorder()
	handler.ServeHTTP(envdRec, envdReq)
	if envdRec.Code != http.StatusForbidden {
		t.Fatalf("envd port status = %d, want 403", envdRec.Code)
	}
}
