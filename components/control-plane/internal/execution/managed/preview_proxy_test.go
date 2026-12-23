package managed_test

import (
	"bufio"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
)

func TestPreviewProxyForwardsHTTPAndWebSocketWithTrafficHeaders(t *testing.T) {
	t.Parallel()

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			hj, ok := w.(http.Hijacker)
			if !ok {
				http.Error(w, "hijack unsupported", http.StatusInternalServerError)
				return
			}
			conn, rw, err := hj.Hijack()
			if err != nil {
				return
			}
			defer func() { _ = conn.Close() }()
			_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
			_, _ = rw.WriteString("ws-sbx=" + r.Header.Get("e2b-sandbox-id") + ":" + r.Header.Get("e2b-sandbox-port") + "\n")
			_ = rw.Flush()
			return
		}
		if r.Header.Get("Authorization") != "" {
			http.Error(w, "control-plane bearer leaked", http.StatusInternalServerError)
			return
		}
		w.Header().Set("X-Got-Host", r.Host)
		w.Header().Set("X-Got-Sandbox", r.Header.Get("e2b-sandbox-id"))
		w.Header().Set("X-Got-Port", r.Header.Get("e2b-sandbox-port"))
		w.Header().Set("X-Got-Access-Token", r.Header.Get("X-Access-Token"))
		w.Header().Set("X-Got-Traffic-Token", r.Header.Get("e2b-traffic-access-token"))
		_, _ = io.WriteString(w, r.URL.RequestURI())
	}))
	defer upstream.Close()

	pool, err := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID:       "e2b-task",
		DefaultTemplate: "tpl-task",
		ClientConfig: e2bclient.Config{
			APIURL:        "https://api.e2b.example",
			SandboxDomain: "e2b.local",
			DataScheme:    "http",
			DataProxyAddr: strings.TrimPrefix(upstream.URL, "http://"),
		},
	})
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	pool.RememberSandbox(t.Context(), "e2b-task", e2bclient.Sandbox{
		SandboxID:          "sbx-99",
		EnvdAccessToken:    "envd-secret",
		TrafficAccessToken: "traffic-secret",
	})

	proxySrv := httptest.NewServer(managed.NewPreviewProxy(pool, "internal-secret"))
	defer proxySrv.Close()

	// Unauthenticated request rejected.
	unauthResp, err := http.Get(proxySrv.URL + "/internal/e2b-preview/e2b-task/sbx-99/3000/app?x=1")
	if err != nil {
		t.Fatalf("unauth Get: %v", err)
	}
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", unauthResp.StatusCode)
	}

	// Authorized HTTP request forwards path, query, Host, and traffic headers while stripping spoofed caller headers.
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, proxySrv.URL+"/internal/e2b-preview/e2b-task/sbx-99/3000/app/index.html?v=2", nil)
	req.Header.Set("Authorization", "Bearer internal-secret")
	req.Header.Set("X-Access-Token", "spoofed")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "/app/index.html?v=2" {
		t.Fatalf("unexpected response status=%d body=%q", resp.StatusCode, string(body))
	}
	if resp.Header.Get("X-Got-Host") != "3000-sbx-99.e2b.local" ||
		resp.Header.Get("X-Got-Sandbox") != "sbx-99" ||
		resp.Header.Get("X-Got-Port") != "3000" ||
		resp.Header.Get("X-Got-Access-Token") != "envd-secret" ||
		resp.Header.Get("X-Got-Traffic-Token") != "traffic-secret" {
		t.Fatalf("unexpected headers forwarded: %#v", resp.Header)
	}

	// WebSocket upgrade passes through as 101 Switching Protocols.
	wsReq, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, proxySrv.URL+"/internal/e2b-preview/e2b-task/sbx-99/5173/ws", nil)
	wsReq.Header.Set("Authorization", "Bearer internal-secret")
	wsReq.Header.Set("Connection", "Upgrade")
	wsReq.Header.Set("Upgrade", "websocket")
	wsResp, err := http.DefaultClient.Do(wsReq)
	if err != nil {
		t.Fatalf("ws Do: %v", err)
	}
	if wsResp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("expected 101 Switching Protocols, got %d", wsResp.StatusCode)
	}
	line, err := bufio.NewReader(wsResp.Body).ReadString('\n')
	_ = wsResp.Body.Close()
	if err != nil || strings.TrimSpace(line) != "ws-sbx=sbx-99:5173" {
		t.Fatalf("unexpected ws payload line=%q err=%v", line, err)
	}

	// Bad port or unknown cluster returns clean 4xx without panicking.
	badPortReq, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, proxySrv.URL+"/internal/e2b-preview/e2b-task/sbx-99/99999/", nil)
	badPortReq.Header.Set("Authorization", "Bearer internal-secret")
	badPortResp, _ := http.DefaultClient.Do(badPortReq)
	_ = badPortResp.Body.Close()
	if badPortResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid port, got %d", badPortResp.StatusCode)
	}

	// Composite fusionSandboxID~e2bSandboxID route accepts Sandbox Gateway HMAC token and rejects forged tokens.
	scopedKey := []byte("0123456789abcdef0123456789abcdef")
	hmacProxy := httptest.NewServer(managed.NewPreviewProxy(pool, "", managed.WithPreviewScopedTokenKey(scopedKey)))
	defer hmacProxy.Close()

	mac := hmac.New(sha256.New, scopedKey)
	_, _ = mac.Write([]byte("sandbox-gateway:fusion-sb-1"))
	scopedTok := hex.EncodeToString(mac.Sum(nil))

	forgedResp, err := http.Get(hmacProxy.URL + "/internal/e2b-preview/e2b-task/fusion-sb-1~sbx-99/3000/app")
	if err != nil {
		t.Fatalf("forged Get: %v", err)
	}
	_ = forgedResp.Body.Close()
	if forgedResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 when HMAC bearer missing on composite preview route, got %d", forgedResp.StatusCode)
	}

	hmacReq, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, hmacProxy.URL+"/internal/e2b-preview/e2b-task/fusion-sb-1~sbx-99/3000/app/v2", nil)
	hmacReq.Header.Set("Authorization", "Bearer "+scopedTok)
	hmacResp, err := http.DefaultClient.Do(hmacReq)
	if err != nil {
		t.Fatalf("hmac Do: %v", err)
	}
	hmacBody, _ := io.ReadAll(hmacResp.Body)
	_ = hmacResp.Body.Close()
	if hmacResp.StatusCode != http.StatusOK || string(hmacBody) != "/app/v2" || hmacResp.Header.Get("X-Got-Host") != "3000-sbx-99.e2b.local" {
		t.Fatalf("unexpected HMAC response status=%d body=%q host=%q", hmacResp.StatusCode, string(hmacBody), hmacResp.Header.Get("X-Got-Host"))
	}
}

func TestPreviewProxySecurityHardening(t *testing.T) {
	t.Parallel()

	upstreamHit := false
	pool, err := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID:       "e2b-task",
		DefaultTemplate: "tpl-task",
		ClientConfig: e2bclient.Config{
			APIURL:        "https://api.e2b.example",
			SandboxDomain: "e2b.local",
			DataScheme:    "http",
			DataProxyAddr: "127.0.0.1:1",
		},
	})
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	pool.RememberSandbox(t.Context(), "e2b-task", e2bclient.Sandbox{SandboxID: "sbx-99", EnvdAccessToken: "envd-secret"})

	// 1. Fail-closed when neither static token nor HMAC key is configured.
	noAuthProxy := httptest.NewServer(managed.NewPreviewProxy(pool, ""))
	defer noAuthProxy.Close()
	noAuthResp, err := http.Get(noAuthProxy.URL + "/internal/e2b-preview/e2b-task/sbx-99/3000/app")
	if err != nil {
		t.Fatalf("noAuth Get: %v", err)
	}
	_ = noAuthResp.Body.Close()
	if noAuthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected fail-closed 401 without token config, got %d", noAuthResp.StatusCode)
	}

	// 2. HMAC mode rejects unauthenticated bare /sbx-99/ route without Bearer.
	scopedKey := []byte("0123456789abcdef0123456789abcdef")
	hmacProxy := httptest.NewServer(managed.NewPreviewProxy(pool, "", managed.WithPreviewScopedTokenKey(scopedKey)))
	defer hmacProxy.Close()
	bareResp, err := http.Get(hmacProxy.URL + "/internal/e2b-preview/e2b-task/sbx-99/3000/app")
	if err != nil {
		t.Fatalf("bare Get: %v", err)
	}
	_ = bareResp.Body.Close()
	if bareResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on unauthenticated bare preview path, got %d", bareResp.StatusCode)
	}

	// 3. Port 49983 (envd control daemon) is blocked with 403 Forbidden.
	staticProxy := httptest.NewServer(managed.NewPreviewProxy(pool, "internal-secret"))
	defer staticProxy.Close()
	envdReq, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, staticProxy.URL+"/internal/e2b-preview/e2b-task/sbx-99/49983/files", nil)
	envdReq.Header.Set("Authorization", "Bearer internal-secret")
	envdResp, err := http.DefaultClient.Do(envdReq)
	if err != nil {
		t.Fatalf("envd Do: %v", err)
	}
	_ = envdResp.Body.Close()
	if envdResp.StatusCode != http.StatusForbidden || upstreamHit {
		t.Fatalf("expected 403 blocking envd port 49983, got %d", envdResp.StatusCode)
	}

	// 4. Upstream transport error does not leak internal DataProxyAddr in 502 response body.
	errReq, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, staticProxy.URL+"/internal/e2b-preview/e2b-task/sbx-99/3000/app", nil)
	errReq.Header.Set("Authorization", "Bearer internal-secret")
	errResp, err := http.DefaultClient.Do(errReq)
	if err != nil {
		t.Fatalf("errReq Do: %v", err)
	}
	errBody, _ := io.ReadAll(errResp.Body)
	_ = errResp.Body.Close()
	if errResp.StatusCode != http.StatusBadGateway || strings.Contains(string(errBody), "127.0.0.1:1") {
		t.Fatalf("expected sanitized 502 without internal IP, status=%d body=%q", errResp.StatusCode, string(errBody))
	}
}

func TestPreviewProxyConcurrentReuseIsolatesPerRequestTargets(t *testing.T) {
	t.Parallel()

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sb := r.Header.Get("e2b-sandbox-id")
		port := r.Header.Get("e2b-sandbox-port")
		_, _ = fmt.Fprintf(w, "%s|%s|%s|%s", sb, port, r.Host, r.URL.Path)
	}))
	defer upstream.Close()

	pool, err := e2bpool.NewPool(e2bpool.ClusterConfig{
		ClusterID:       "e2b-conc",
		DefaultTemplate: "tpl-conc",
		ClientConfig: e2bclient.Config{
			APIURL:        "https://api.e2b.example",
			SandboxDomain: "e2b.local",
			DataScheme:    "http",
			DataProxyAddr: strings.TrimPrefix(upstream.URL, "http://"),
		},
	})
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	for i := range 4 {
		pool.RememberSandbox(t.Context(), "e2b-conc", e2bclient.Sandbox{
			SandboxID:       fmt.Sprintf("sbx-%d", i),
			EnvdAccessToken: fmt.Sprintf("tok-%d", i),
		})
	}
	proxySrv := httptest.NewServer(managed.NewPreviewProxy(pool, "internal-secret"))
	defer proxySrv.Close()

	var wg sync.WaitGroup
	errs := make(chan error, 32)
	for i := range 32 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			sb := fmt.Sprintf("sbx-%d", idx%4)
			port := 3000 + (idx % 3)
			subPath := fmt.Sprintf("/asset-%d.js", idx)
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet,
				fmt.Sprintf("%s/internal/e2b-preview/e2b-conc/%s/%d%s", proxySrv.URL, sb, port, subPath), nil)
			if err != nil {
				errs <- err
				return
			}
			req.Header.Set("Authorization", "Bearer internal-secret")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				errs <- err
				return
			}
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			want := fmt.Sprintf("%s|%d|%d-%s.e2b.local|%s", sb, port, port, sb, subPath)
			if resp.StatusCode != http.StatusOK || string(body) != want {
				errs <- fmt.Errorf("req %d status=%d got=%q want=%q", idx, resp.StatusCode, string(body), want)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}
