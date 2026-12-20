package agentsandbox

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

// 旧 Pod 身份即使携带合法 CR properties，也不能被重新解释或产生资源副作用。
func TestOperationsRejectForeignProviderIdentityBeforeKubernetes(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("rejected identity contacted Kubernetes: %s %s", r.Method, r.URL.Path)
		http.Error(w, "unexpected request", http.StatusInternalServerError)
	}))
	t.Cleanup(server.Close)
	adapter := newAdapter(t, server.URL)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	now := time.Now()
	operations := map[string]func(sandbox.Handle) error{
		"get":       func(h sandbox.Handle) error { _, err := adapter.Get(t.Context(), h); return err },
		"bind":      func(h sandbox.Handle) error { return adapter.Bind(t.Context(), h, "task-42", "workspace-a") },
		"delete":    func(h sandbox.Handle) error { return adapter.Delete(t.Context(), h) },
		"seal":      func(h sandbox.Handle) error { return adapter.SealSecrets(t.Context(), h) },
		"retention": func(h sandbox.Handle) error { return adapter.MarkRetention(t.Context(), h, now, now.Add(time.Hour)) },
		"stop":      func(h sandbox.Handle) error { return adapter.Stop(t.Context(), h) },
		"start":     func(h sandbox.Handle) error { return adapter.Start(t.Context(), h) },
		"retire":    func(h sandbox.Handle) error { return adapter.RetireRuntime(ctx, h) },
		"inspect":   func(h sandbox.Handle) error { _, err := adapter.InspectDevelopmentRuntime(t.Context(), h); return err },
	}
	for _, identity := range []struct{ name, id, provider string }{
		{"direct-pod", "kubernetes:fusion/fusion-task-sandbox-42", "kubernetes"},
		{"foreign-id", "kubernetes:fusion/fusion-task-sandbox-42", "agent-sandbox"},
		{"foreign-provider", "agentsandbox:fusion/fusion-task-sandbox-42", "kubernetes"},
		{"missing-identity", "", ""},
	} {
		t.Run(identity.name, func(t *testing.T) {
			handle := testHandle()
			handle.ID, handle.ProviderID = identity.id, identity.provider
			for name, operation := range operations {
				t.Run(name, func(t *testing.T) {
					if err := operation(handle); err == nil || !strings.Contains(err.Error(), "does not belong") {
						t.Fatalf("foreign identity error = %v", err)
					}
				})
			}
		})
	}
}

// CRD 缺失与 API 故障都必须保留错误，不通过直接 Pod 列表拼出成功结果。
func TestDiscoveryUsesOnlySandboxCRAndPropagatesAPIErrors(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusNotFound, http.StatusServiceUnavailable} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			requests := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests++
				if r.Method != http.MethodGet || r.URL.Path != "/apis/agents.x-k8s.io/v1beta1/namespaces/fusion/sandboxes" {
					t.Errorf("unexpected discovery: %s %s", r.Method, r.URL.Path)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(status)
				_, _ = w.Write([]byte(`{"items":[{"metadata":{"name":"current","labels":{"fusion.io/installation-id":"fusion-local","fusion.io/task-id":"task-42"}}}]}`))
			}))
			t.Cleanup(server.Close)
			handles, err := newAdapter(t, server.URL).List(t.Context())
			if status == http.StatusOK {
				if err != nil || len(handles) != 1 || handles[0].ID != "agentsandbox:fusion/current" || handles[0].ProviderID != "agent-sandbox" {
					t.Fatalf("List = %#v, %v", handles, err)
				}
			} else if err == nil || len(handles) != 0 {
				t.Fatalf("failed discovery reported success: %#v, %v", handles, err)
			}
			if requests != 1 {
				t.Fatalf("expected one CR query, got %d", requests)
			}
		})
	}
}
