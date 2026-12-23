package maasintegration

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestManagementTokenNeverFollowsRedirects(t *testing.T) {
	var leaked atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Platform-Authorization") != "" {
			leaked.Add(1)
		}
		w.WriteHeader(200)
	}))
	defer target.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()
	client := newManagementClient(Config{ControlPlaneURL: redirect.URL, IntegrationToken: "integration-test-token"})
	if err := client.capabilities(t.Context()); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if leaked.Load() != 0 {
		t.Fatal("management token leaked through redirect")
	}
}

func TestManagementResponseBoundsAndVersionValidation(t *testing.T) {
	for _, body := range []string{`{}`, `{"data":{}}`, `{"code":1,"data":{}}`, `{"code":0,"data":null}`, `{"code":0,"data":{}`, strings.Repeat("x", (1<<20)+1), `{"code":0,"data":{"version":"v2","catalog_version":"ai-gateway.v1"}}`, `{"code":0,"data":{"version":"v1","catalog_version":"ai-gateway.v1","operations":[]}}`} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }))
		client := newManagementClient(Config{ControlPlaneURL: server.URL, IntegrationToken: "integration-test-token"})
		if err := client.capabilities(t.Context()); !errors.Is(err, ErrUnavailable) {
			t.Fatal("invalid or unsupported response accepted")
		}
		server.Close()
	}
}

func TestManagementRejectsMismatchedIdentityAndInvalidCredential(t *testing.T) {
	for _, body := range []string{`{"code":0,"data":{"member":{"id":"remote","external_id":"other-user"}}}`, `{"code":0,"data":{"key_id":"remote","api_key":"secret","generation":0}}`, `{"code":0,"data":{"key_id":"remote","api_key":"secret\nheader","generation":1}}`} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }))
		client := newManagementClient(Config{ControlPlaneURL: server.URL, IntegrationToken: "integration-test-token"})
		if err := client.ensureMember(t.Context(), memberRequest{ExternalID: "user"}); !errors.Is(err, ErrUnavailable) {
			t.Fatal(err)
		}
		if _, err := client.ensureCredential(t.Context(), "user", false); !errors.Is(err, ErrUnavailable) {
			t.Fatal(err)
		}
		server.Close()
	}
}

func TestManagementCircuitBreakerOpensOnRepeatedFailures(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()

	client := newManagementClient(Config{ControlPlaneURL: server.URL, IntegrationToken: "integration-test-token"})
	for range 5 {
		if err := client.capabilities(t.Context()); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("expected ErrUnavailable before open, got %v", err)
		}
	}
	// 熔断开启后应快速失败，不再继续请求下游。
	err := client.capabilities(t.Context())
	if !errors.Is(err, ErrUnavailable) || hits.Load() != 5 {
		t.Fatalf("expected short-circuit ErrUnavailable at hits=5, got err=%v hits=%d", err, hits.Load())
	}
}
