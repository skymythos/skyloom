package managed_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
)

func TestModelProxyLeaseInjectionStreamingUsageAndRevocation(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var gotAuth, gotAPIKey, gotPath string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotAuth = r.Header.Get("Authorization")
		gotAPIKey = r.Header.Get("x-api-key")
		gotPath = r.URL.Path
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprintln(w, `data: {"type":"message_start","message":{"usage":{"input_tokens":120}}}`)
		_, _ = fmt.Fprintln(w, `data: {"type":"message_delta","usage":{"output_tokens":45}}`)
	}))
	defer upstream.Close()

	now := time.Unix(1700000000, 0).UTC()
	var proxySrv *httptest.Server
	proxy := managed.NewModelProxy(managed.ModelProxyConfig{
		Now: func() time.Time { return now },
	})
	proxySrv = httptest.NewServer(proxy)
	defer proxySrv.Close()

	proxyWithBase := managed.NewModelProxy(managed.ModelProxyConfig{
		InternalBaseURL: proxySrv.URL,
		Now:             func() time.Time { return now },
	})
	handlerSrv := httptest.NewServer(proxyWithBase)
	defer handlerSrv.Close()
	proxyWithBase = managed.NewModelProxy(managed.ModelProxyConfig{
		InternalBaseURL: handlerSrv.URL,
		Now:             func() time.Time { return now },
	})
	handlerSrv.Config.Handler = proxyWithBase

	leaseToken, baseURL, err := proxyWithBase.MintLease(managed.ModelLeaseSpec{
		RunKey:   "ws/run/node",
		Protocol: "anthropic-messages",
		BaseURL:  upstream.URL + "/anthropic",
		APIKey:   "sk-real-secret-never-in-sandbox",
		TTL:      5 * time.Minute,
	})
	if err != nil {
		t.Fatalf("MintLease: %v", err)
	}
	if !strings.HasPrefix(leaseToken, "fmg_") || strings.Contains(baseURL, "sk-real") {
		t.Fatalf("unexpected lease token/url: token=%q baseURL=%q", leaseToken, baseURL)
	}

	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, baseURL+"/v1/messages", strings.NewReader(`{}`))
	req.Header.Set("x-api-key", leaseToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	_, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}

	mu.Lock()
	if gotPath != "/anthropic/v1/messages" || gotAPIKey != "sk-real-secret-never-in-sandbox" || gotAuth != "" {
		mu.Unlock()
		t.Fatalf("unexpected upstream request path=%q apiKey=%q auth=%q", gotPath, gotAPIKey, gotAuth)
	}
	mu.Unlock()

	// Wrong token rejected.
	badReq, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, baseURL+"/v1/messages", strings.NewReader(`{}`))
	badReq.Header.Set("x-api-key", "fmg_wrong")
	badResp, _ := http.DefaultClient.Do(badReq)
	_ = badResp.Body.Close()
	if badResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on wrong token, got %d", badResp.StatusCode)
	}

	// Revocation returns token usage and immediately blocks subsequent calls.
	usage := proxyWithBase.RevokeLease(leaseToken)
	if usage.InputTokens != 120 || usage.OutputTokens != 45 {
		t.Fatalf("unexpected ModelUsage: %#v", usage)
	}
	afterReq, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, baseURL+"/v1/messages", strings.NewReader(`{}`))
	afterReq.Header.Set("x-api-key", leaseToken)
	afterResp, _ := http.DefaultClient.Do(afterReq)
	_ = afterResp.Body.Close()
	if afterResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 after revocation, got %d", afterResp.StatusCode)
	}
}

func TestModelProxyRedactsUpstreamErrorAndSweepsExpiredLeases(t *testing.T) {
	t.Parallel()

	now := time.Unix(1700000000, 0).UTC()
	var proxy *managed.ModelProxy
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxy.ServeHTTP(w, r)
	}))
	defer srv.Close()

	proxy = managed.NewModelProxy(managed.ModelProxyConfig{
		InternalBaseURL: srv.URL,
		DefaultTTL:      time.Minute,
		Now:             func() time.Time { return now },
	})

	tok1, base1, err := proxy.MintLease(managed.ModelLeaseSpec{
		RunKey:   "ws/run-1/n1",
		Protocol: "openai-responses",
		BaseURL:  "http://127.0.0.1:1/internal-llm",
		APIKey:   "sk-real-key-1",
	})
	if err != nil {
		t.Fatalf("MintLease 1: %v", err)
	}

	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, base1+"/v1/responses", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+tok1)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("Do dead upstream: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway || strings.Contains(string(body), "127.0.0.1:1") || strings.Contains(string(body), "internal-llm") {
		t.Fatalf("expected sanitized 502 response, status=%d body=%q", resp.StatusCode, string(body))
	}

	// Advance clock past TTL and mint a second lease to trigger sweep of tok1.
	now = now.Add(2 * time.Minute)
	tok2, _, err := proxy.MintLease(managed.ModelLeaseSpec{
		RunKey:   "ws/run-2/n1",
		Protocol: "openai-responses",
		BaseURL:  "https://llm.example/v1",
		APIKey:   "sk-real-key-2",
	})
	if err != nil || tok2 == "" {
		t.Fatalf("MintLease 2: %v", err)
	}

	expReq, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, base1+"/v1/responses", strings.NewReader(`{}`))
	expReq.Header.Set("Authorization", "Bearer "+tok1)
	expResp, err := http.DefaultClient.Do(expReq)
	if err != nil {
		t.Fatalf("Do expired: %v", err)
	}
	_ = expResp.Body.Close()
	if expResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for swept expired lease, got %d", expResp.StatusCode)
	}
}

func TestModelProxyCountsUsageAfterUltraLongSSELine(t *testing.T) {
	t.Parallel()

	longChunk := strings.Repeat("x", 300*1024)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"chunk\":\""+longChunk+"\"}\n")
		_, _ = io.WriteString(w, "data: {\"usage\":{\"input_tokens\":120,\"output_tokens\":45,\"cache_read_input_tokens\":300,\"cache_creation_input_tokens\":60}}\n")
	}))
	defer upstream.Close()

	var proxy *managed.ModelProxy
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxy.ServeHTTP(w, r)
	}))
	defer proxySrv.Close()

	proxy = managed.NewModelProxy(managed.ModelProxyConfig{
		InternalBaseURL: proxySrv.URL,
	})
	tok, baseURL, err := proxy.MintLease(managed.ModelLeaseSpec{
		RunKey:   "ws/run-long-sse/n1",
		Protocol: "anthropic-messages",
		BaseURL:  upstream.URL,
		APIKey:   "sk-upstream",
	})
	if err != nil {
		t.Fatalf("MintLease: %v", err)
	}
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, baseURL+"/v1/messages", strings.NewReader(`{}`))
	req.Header.Set("x-api-key", tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	_, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", resp.StatusCode)
	}
	usage := proxy.RevokeLease(tok)
	if usage.InputTokens != 120 || usage.OutputTokens != 45 || usage.CacheReadTokens != 300 || usage.CacheWriteTokens != 60 {
		t.Fatalf("expected usage {120, 45, 300, 60} after >256KiB SSE line, got %+v", usage)
	}
}

func TestModelProxyCountsOpenAIResponsesSSEUsage(t *testing.T) {
	t.Parallel()

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: response.completed\n")
		_, _ = io.WriteString(w, "data: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"input_tokens\":150,\"output_tokens\":35}}}\n\n")
	}))
	defer upstream.Close()

	var proxy *managed.ModelProxy
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxy.ServeHTTP(w, r)
	}))
	defer proxySrv.Close()

	proxy = managed.NewModelProxy(managed.ModelProxyConfig{InternalBaseURL: proxySrv.URL})
	tok, baseURL, err := proxy.MintLease(managed.ModelLeaseSpec{
		RunKey:   "ws/run-responses/n1",
		Protocol: "openai-responses",
		BaseURL:  upstream.URL + "/v1",
		APIKey:   "sk-upstream",
	})
	if err != nil {
		t.Fatalf("MintLease: %v", err)
	}
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, baseURL+"/responses", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	_, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	usage := proxy.RevokeLease(tok)
	if usage.InputTokens != 150 || usage.OutputTokens != 35 {
		t.Fatalf("expected responses SSE usage {150, 35}, got %+v", usage)
	}
}

func TestModelProxyDeduplicatesTrailingV1Prefix(t *testing.T) {
	t.Parallel()

	var gotPath string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	var proxy *managed.ModelProxy
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxy.ServeHTTP(w, r)
	}))
	defer proxySrv.Close()

	proxy = managed.NewModelProxy(managed.ModelProxyConfig{InternalBaseURL: proxySrv.URL})
	tok, baseURL, err := proxy.MintLease(managed.ModelLeaseSpec{
		RunKey:   "ws/run-v1-dedup/n1",
		Protocol: "anthropic-messages",
		BaseURL:  upstream.URL + "/v1",
		APIKey:   "sk-upstream",
	})
	if err != nil {
		t.Fatalf("MintLease: %v", err)
	}
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, baseURL+"/v1/messages", strings.NewReader(`{}`))
	req.Header.Set("x-api-key", tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || gotPath != "/v1/messages" {
		t.Fatalf("expected /v1/messages, got status=%d path=%q", resp.StatusCode, gotPath)
	}
}

func TestModelProxySessionLeaseReusesChannelBlocksIdleAndSupportsQueuedOverlap(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var gotAuth string
	var inTok, outTok int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotAuth = r.Header.Get("Authorization")
		curIn, curOut := inTok, outTok
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprintf(w, "data: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"input_tokens\":%d,\"output_tokens\":%d}}}\n\n", curIn, curOut)
	}))
	defer upstream.Close()

	now := time.Unix(1700000000, 0).UTC()
	var proxy *managed.ModelProxy
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxy.ServeHTTP(w, r)
	}))
	defer proxySrv.Close()

	proxy = managed.NewModelProxy(managed.ModelProxyConfig{
		InternalBaseURL: proxySrv.URL,
		DefaultTTL:      5 * time.Minute,
		Now:             func() time.Time { return now },
	})

	callProxy := func(url, token string) int {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url+"/v1/responses", strings.NewReader(`{}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode
	}

	slotKey := "ws-1\x00conv-1\x00session\x00openai-responses"
	tok1, base1, revoke1, err := proxy.OpenSessionLease(slotKey, managed.ModelLeaseSpec{
		RunKey:   "ws-1:conv-1:turn-1",
		Protocol: "openai-responses",
		BaseURL:  upstream.URL,
		APIKey:   "sk-turn-1",
	})
	if err != nil {
		t.Fatalf("OpenSessionLease turn-1: %v", err)
	}

	mu.Lock()
	inTok, outTok = 100, 25
	mu.Unlock()
	if status := callProxy(base1, tok1); status != http.StatusOK {
		t.Fatalf("expected 200 during active turn-1, got %d", status)
	}
	mu.Lock()
	if gotAuth != "Bearer sk-turn-1" {
		mu.Unlock()
		t.Fatalf("expected turn-1 upstream key, got %q", gotAuth)
	}
	mu.Unlock()

	usage1 := revoke1()
	if usage1.InputTokens != 100 || usage1.OutputTokens != 25 {
		t.Fatalf("unexpected turn-1 usage: %+v", usage1)
	}

	if status := callProxy(base1, tok1); status != http.StatusUnauthorized {
		t.Fatalf("expected 401 when session slot is idle between turns, got %d", status)
	}

	tok2, base2, revoke2, err := proxy.OpenSessionLease(slotKey, managed.ModelLeaseSpec{
		RunKey:   "ws-1:conv-1:turn-2",
		Protocol: "openai-responses",
		BaseURL:  upstream.URL,
		APIKey:   "sk-turn-2",
	})
	if err != nil {
		t.Fatalf("OpenSessionLease turn-2: %v", err)
	}
	if tok2 != tok1 || base2 != base1 {
		t.Fatalf("expected stable slot across turns, got (%q, %q) vs (%q, %q)", tok2, base2, tok1, base1)
	}

	tok3, base3, revoke3, err := proxy.OpenSessionLease(slotKey, managed.ModelLeaseSpec{
		RunKey:   "ws-1:conv-1:turn-3",
		Protocol: "openai-responses",
		BaseURL:  upstream.URL,
		APIKey:   "sk-turn-3",
	})
	if err != nil {
		t.Fatalf("OpenSessionLease queued turn-3: %v", err)
	}
	if tok3 != tok1 || base3 != base1 {
		t.Fatalf("expected stable slot for queued turn-3, got (%q, %q)", tok3, base3)
	}

	mu.Lock()
	inTok, outTok = 200, 40
	mu.Unlock()
	if status := callProxy(base2, tok2); status != http.StatusOK {
		t.Fatalf("expected 200 while turn-2 active, got %d", status)
	}
	mu.Lock()
	if gotAuth != "Bearer sk-turn-2" {
		mu.Unlock()
		t.Fatalf("expected active head grant sk-turn-2, got %q", gotAuth)
	}
	mu.Unlock()

	usage2 := revoke2()
	if usage2.InputTokens != 200 || usage2.OutputTokens != 40 {
		t.Fatalf("unexpected turn-2 usage: %+v", usage2)
	}

	mu.Lock()
	inTok, outTok = 300, 60
	mu.Unlock()
	if status := callProxy(base3, tok3); status != http.StatusOK {
		t.Fatalf("expected 200 after handoff to queued turn-3, got %d", status)
	}
	mu.Lock()
	if gotAuth != "Bearer sk-turn-3" {
		mu.Unlock()
		t.Fatalf("expected handoff grant sk-turn-3, got %q", gotAuth)
	}
	mu.Unlock()

	usage3 := revoke3()
	if usage3.InputTokens != 300 || usage3.OutputTokens != 60 {
		t.Fatalf("unexpected turn-3 usage: %+v", usage3)
	}
	if status := callProxy(base3, tok3); status != http.StatusUnauthorized {
		t.Fatalf("expected 401 after all queued grants revoked, got %d", status)
	}
}
