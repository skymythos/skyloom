package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	sandboxaccessv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/sandboxaccess/v1"
	sandboxaccesssemantic "github.com/SkyMythos-ai/fusion-harness/contracts/sandboxaccess/v1"
	"github.com/coder/websocket"
)

type fakeResolver struct {
	mu    sync.Mutex
	route Route
	err   error
}

func (f *fakeResolver) Resolve(context.Context, *sandboxaccessv1.SandboxAccessGrant, sandboxaccessv1.SandboxApp) (Route, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.route, f.err
}

func (f *fakeResolver) setGeneration(generation uint64) {
	f.mu.Lock()
	f.route.RuntimeGeneration = generation
	f.mu.Unlock()
}

func TestHandlerExchangesOnceAndProxiesHTTPWithoutLeakingCookie(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Security-Policy", "default-src 'self'")
		_ = json.NewEncoder(writer).Encode(map[string]string{"path": request.URL.Path, "authorization": request.Header.Get("Authorization"), "cookie": request.Header.Get("Cookie"), "user": request.Header.Get("X-Forwarded-User")})
	}))
	defer upstream.Close()
	handler, token, path := testHandler(t, upstream.URL, time.Second)
	server := httptest.NewServer(handler)
	defer server.Close()
	client := clientWithJar(t)
	exchange(t, client, server.URL, token, "agent", http.StatusOK)
	exchange(t, clientWithJar(t), server.URL, token, "agent", http.StatusUnauthorized)
	response, err := client.Get(server.URL + path + "folder/file?x=1")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var value map[string]string
	if err = json.NewDecoder(response.Body).Decode(&value); err != nil {
		t.Fatal(err)
	}
	if value["path"] != path+"folder/file" || value["authorization"] != "Bearer runner-secret" || value["cookie"] != "" || value["user"] != "user-1" {
		t.Fatalf("upstream request=%v", value)
	}
	policies := strings.Join(response.Header.Values("Content-Security-Policy"), "\n")
	if !strings.Contains(policies, "default-src 'self'") || !strings.Contains(policies, "frame-ancestors 'self'") {
		t.Fatalf("proxied Content-Security-Policy values=%q", policies)
	}
	assetResponse, err := client.Get(server.URL + "/sandboxes/workspace-1/task-1/terminal/")
	if err != nil {
		t.Fatal(err)
	}
	defer assetResponse.Body.Close()
	if assetResponse.StatusCode != http.StatusUnauthorized {
		t.Fatalf("terminal access status=%d", assetResponse.StatusCode)
	}
}

func TestHandlerStoresIndependentSessionCookieAndRejectsGrantToken(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(writer, "ok") }))
	defer upstream.Close()
	handler, token, path := testHandler(t, upstream.URL, time.Second)
	server := httptest.NewServer(handler)
	defer server.Close()
	client := clientWithJar(t)
	exchange(t, client, server.URL, token, "agent", http.StatusOK)
	serverURL, _ := url.Parse(server.URL + path)
	cookies := client.Jar.Cookies(serverURL)
	if len(cookies) != 1 || cookies[0].Name != sessionCookie || cookies[0].Value == token || len(cookies[0].Value) != 64 {
		t.Fatalf("session cookie = %#v token=%q", cookies, token)
	}
	request, err := http.NewRequest(http.MethodGet, server.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("grant token replay status=%d", response.StatusCode)
	}
}

func TestHandlerFailsClosedWhenRuntimeGenerationChanges(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(writer, "ok") }))
	defer upstream.Close()
	handler, token, path := testHandler(t, upstream.URL, time.Second)
	server := httptest.NewServer(handler)
	defer server.Close()
	client := clientWithJar(t)
	exchange(t, client, server.URL, token, "agent", http.StatusOK)
	handler.resolver.(*fakeResolver).setGeneration(2)
	response, err := client.Get(server.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status=%d", response.StatusCode)
	}
}

func TestHandlerExchangesCanonicalAttemptTarget(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/sandboxes/workspace-1/task-1/agent/g/1/worknodes/frontend/attempts/2/" || r.Header.Get("Authorization") != "Bearer runner-secret" || r.Header.Get("Cookie") != "" {
			t.Errorf("unexpected IDE upstream scope or authentication")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = io.WriteString(w, "attempt IDE")
	}))
	defer upstream.Close()
	target := "g/1/worknodes/frontend/attempts/2/"
	handler, token, path := testHandlerForGrant(t, upstream.URL, time.Second, sandboxaccessv1.SandboxApp_SANDBOX_APP_AGENT, target)
	server := httptest.NewServer(handler)
	defer server.Close()
	payload, _ := json.Marshal(map[string]string{"token": token, "app": "agent", "target": target})
	client := clientWithJar(t)
	response, err := client.Post(server.URL+"/_session", "application/json", bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var result map[string]string
	if err = json.NewDecoder(response.Body).Decode(&result); err != nil || result["path"] != path {
		t.Fatalf("exchange = %#v, %v", result, err)
	}
	for _, test := range []struct {
		path   string
		status int
	}{
		{path, http.StatusOK},
		{strings.Replace(path, "/attempts/2/", "/attempts/3/", 1), http.StatusUnauthorized},
		{strings.Replace(path, "/worknodes/frontend/", "/worknodes/backend/", 1), http.StatusUnauthorized},
		{strings.Replace(path, "/g/1/", "/g/2/", 1), http.StatusUnauthorized},
	} {
		request, _ := http.NewRequest(http.MethodGet, server.URL+test.path, nil)
		// 即使客户端主动把合法会话 Cookie 带到另一个 Attempt，网关仍必须拒绝。
		for _, cookie := range response.Cookies() {
			request.AddCookie(cookie)
		}
		proxied, err := client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(proxied.Body)
		proxied.Body.Close()
		if err != nil || proxied.StatusCode != test.status || test.status == http.StatusOK && string(body) != "attempt IDE" {
			t.Fatalf("GET %s = %d %q, %v", test.path, proxied.StatusCode, body, err)
		}
	}
	handler.resolver.(*fakeResolver).setGeneration(2)
	stale, err := client.Get(server.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer stale.Body.Close()
	if stale.StatusCode != http.StatusUnauthorized {
		t.Fatalf("stale IDE runtime status = %d", stale.StatusCode)
	}
}

func TestHandlerRequiresCanonicalTargetForSessionTerminal(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	sealer, err := sandboxaccesssemantic.NewSealer(bytes.Repeat([]byte{4}, 32))
	if err != nil {
		t.Fatal(err)
	}
	target := "g/3/worknodes/code/attempts/2/"
	grant := &sandboxaccessv1.SandboxAccessGrant{GrantId: "session-terminal-grant", SubjectId: "user-1", WorkspaceId: "workspace-1", TaskId: "task-1", RuntimeGeneration: 3, IssuedAtUnixMillis: now.UnixMilli(), ExpiresAtUnixMillis: now.Add(5 * time.Minute).UnixMilli(), AllowedApps: []sandboxaccessv1.SandboxApp{sandboxaccessv1.SandboxApp_SANDBOX_APP_SESSION_TERMINAL}, Target: target}
	token, err := sealer.Seal(grant)
	if err != nil {
		t.Fatal(err)
	}
	upstream, _ := url.Parse("http://127.0.0.1:8082")
	handler, err := New(Config{Sealer: sealer, Resolver: &fakeResolver{route: Route{Upstream: upstream, UpstreamBearer: "runner-secret", RuntimeGeneration: 3}}})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	post := func(target string) *http.Response {
		t.Helper()
		payload, _ := json.Marshal(map[string]string{"token": token, "app": "session-terminal", "target": target})
		response, postErr := clientWithJar(t).Post(server.URL+"/_session", "application/json", bytes.NewReader(payload))
		if postErr != nil {
			t.Fatal(postErr)
		}
		return response
	}
	invalid := post("")
	invalid.Body.Close()
	if invalid.StatusCode != http.StatusUnauthorized {
		t.Fatalf("empty target status = %d", invalid.StatusCode)
	}
	valid := post(target)
	defer valid.Body.Close()
	var result map[string]string
	if valid.StatusCode != http.StatusOK || json.NewDecoder(valid.Body).Decode(&result) != nil || result["path"] != "/sandboxes/workspace-1/task-1/session-terminal/g/3/worknodes/code/attempts/2/" {
		t.Fatalf("targeted exchange = %d %#v", valid.StatusCode, result)
	}
}

func TestHandlerAllowsMultipleTrustedFrameAncestors(t *testing.T) {
	sealer, err := sandboxaccesssemantic.NewSealer(bytes.Repeat([]byte{3}, 32))
	if err != nil {
		t.Fatal(err)
	}
	handler, err := New(Config{
		Sealer:        sealer,
		Resolver:      &fakeResolver{},
		FrameAncestor: "http://fusion.localhost http://127.0.0.1:30080 http://127.0.0.1:30080",
	})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/_auth", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	want := "default-src 'none'; script-src 'unsafe-inline'; connect-src 'self'; frame-ancestors 'self' http://fusion.localhost http://127.0.0.1:30080"
	if got := response.Header().Get("Content-Security-Policy"); got != want {
		t.Fatalf("Content-Security-Policy=%q want=%q", got, want)
	}
}

func TestHandlerAllowsOnlyTrustedConsoleOriginForSessionExchange(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer upstream.Close()
	handler, token, _ := testHandler(t, upstream.URL, time.Second)
	handler.trustedOrigins = []string{"https://console.example"}
	server := httptest.NewServer(handler)
	defer server.Close()

	payload, _ := json.Marshal(map[string]string{"token": token, "app": "agent", "target": ""})
	request, _ := http.NewRequest(http.MethodPost, server.URL+"/_session", bytes.NewReader(payload))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "https://console.example")
	response, err := clientWithJar(t).Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK || response.Header.Get("Access-Control-Allow-Origin") != "https://console.example" || response.Header.Get("Access-Control-Allow-Credentials") != "true" {
		t.Fatalf("trusted origin response = %d %#v", response.StatusCode, response.Header)
	}

	blocked, _ := http.NewRequest(http.MethodOptions, server.URL+"/_session", nil)
	blocked.Header.Set("Origin", "https://attacker.example")
	blockedResponse, err := http.DefaultClient.Do(blocked)
	if err != nil {
		t.Fatal(err)
	}
	blockedResponse.Body.Close()
	if blockedResponse.StatusCode != http.StatusForbidden || blockedResponse.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("untrusted origin response = %d %#v", blockedResponse.StatusCode, blockedResponse.Header)
	}
}

func TestHandlerRejectsUnsafeFrameAncestor(t *testing.T) {
	sealer, err := sandboxaccesssemantic.NewSealer(bytes.Repeat([]byte{3}, 32))
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"*", "https://user@example.test", "https://example.test/path", "javascript://example.test"} {
		if _, err = New(Config{Sealer: sealer, Resolver: &fakeResolver{}, FrameAncestor: value}); err == nil {
			t.Fatalf("FrameAncestor %q accepted", value)
		}
	}
}

func TestHandlerProxiesWebSocketAndClosesOnFenceChange(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		connection, err := websocket.Accept(writer, request, &websocket.AcceptOptions{Subprotocols: []string{"tty"}})
		if err != nil {
			return
		}
		if connection.Subprotocol() != "tty" {
			_ = connection.Close(websocket.StatusPolicyViolation, "terminal subprotocol required")
			return
		}
		connection.SetReadLimit(-1)
		defer connection.CloseNow()
		messageType, message, err := connection.Read(request.Context())
		if err == nil {
			_ = connection.Write(request.Context(), messageType, message)
		}
		_, _, _ = connection.Read(request.Context())
	}))
	defer upstream.Close()
	handler, token, path := testHandler(t, upstream.URL, 20*time.Millisecond)
	server := httptest.NewServer(handler)
	defer server.Close()
	client := clientWithJar(t)
	exchange(t, client, server.URL, token, "agent", http.StatusOK)
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + path + "socket"
	headers := http.Header{}
	serverURL, _ := url.Parse(server.URL + path + "socket")
	for _, cookie := range client.Jar.Cookies(serverURL) {
		headers.Add("Cookie", cookie.String())
	}
	connection, _, err := websocket.Dial(t.Context(), wsURL, &websocket.DialOptions{HTTPHeader: headers, Subprotocols: []string{"tty"}})
	if err != nil {
		t.Fatal(err)
	}
	defer connection.CloseNow()
	if connection.Subprotocol() != "tty" {
		t.Fatalf("subprotocol = %q, want tty", connection.Subprotocol())
	}
	connection.SetReadLimit(-1)
	payload := bytes.Repeat([]byte("official-ui-state"), 4096)
	if err = connection.Write(t.Context(), websocket.MessageText, payload); err != nil {
		t.Fatal(err)
	}
	_, message, err := connection.Read(t.Context())
	if err != nil || !bytes.Equal(message, payload) {
		t.Fatalf("message size=%d err=%v", len(message), err)
	}
	handler.resolver.(*fakeResolver).setGeneration(2)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if _, _, err = connection.Read(ctx); err == nil {
		t.Fatal("expected fenced websocket to close")
	}
}

func TestTerminalWebSocketRequiresNativeProtocolAndClosesWhenGrantExpires(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		connection, err := websocket.Accept(writer, request, &websocket.AcceptOptions{Subprotocols: []string{terminalSubprotocol}})
		if err != nil {
			return
		}
		defer connection.CloseNow()
		_, _, _ = connection.Read(request.Context())
	}))
	defer upstream.Close()
	handler, token, path := testHandlerForGrant(t, upstream.URL, 20*time.Millisecond, sandboxaccessv1.SandboxApp_SANDBOX_APP_TERMINAL, "")
	var expired atomic.Bool
	handler.now = func() time.Time {
		now := time.Now()
		if expired.Load() {
			return now.Add(10 * time.Minute)
		}
		return now
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	client := clientWithJar(t)
	exchange(t, client, server.URL, token, "terminal", http.StatusOK)
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + path + "ws"
	headers := http.Header{}
	serverURL, _ := url.Parse(server.URL + path + "ws")
	for _, cookie := range client.Jar.Cookies(serverURL) {
		headers.Add("Cookie", cookie.String())
	}
	if rejected, response, err := websocket.Dial(t.Context(), wsURL, &websocket.DialOptions{HTTPHeader: headers, Subprotocols: []string{"tty"}}); err == nil {
		rejected.CloseNow()
		t.Fatal("legacy terminal subprotocol was accepted")
	} else if response == nil || response.StatusCode != http.StatusBadRequest {
		t.Fatalf("legacy protocol response = %#v, %v", response, err)
	}
	connection, _, err := websocket.Dial(t.Context(), wsURL, &websocket.DialOptions{HTTPHeader: headers, Subprotocols: []string{terminalSubprotocol}})
	if err != nil {
		t.Fatal(err)
	}
	defer connection.CloseNow()
	expired.Store(true)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if _, _, err = connection.Read(ctx); err == nil {
		t.Fatal("expired terminal grant kept websocket open")
	}
}

func testHandler(t *testing.T, upstream string, fenceInterval time.Duration) (*Handler, string, string) {
	return testHandlerForGrant(t, upstream, fenceInterval, sandboxaccessv1.SandboxApp_SANDBOX_APP_AGENT, "")
}

func testHandlerForGrant(t *testing.T, upstream string, fenceInterval time.Duration, app sandboxaccessv1.SandboxApp, target string) (*Handler, string, string) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	sealer, err := sandboxaccesssemantic.NewSealer(bytes.Repeat([]byte{3}, 32))
	if err != nil {
		t.Fatal(err)
	}
	grant := &sandboxaccessv1.SandboxAccessGrant{GrantId: "grant-1", SubjectId: "user-1", WorkspaceId: "workspace-1", TaskId: "task-1", RuntimeGeneration: 1, IssuedAtUnixMillis: now.UnixMilli(), ExpiresAtUnixMillis: now.Add(5 * time.Minute).UnixMilli(), AllowedApps: []sandboxaccessv1.SandboxApp{app}, Target: target}
	token, err := sealer.Seal(grant)
	if err != nil {
		t.Fatal(err)
	}
	parsed, _ := url.Parse(upstream)
	resolver := &fakeResolver{route: Route{Upstream: parsed, UpstreamBearer: "runner-secret", RuntimeGeneration: 1}}
	handler, err := New(Config{Sealer: sealer, Resolver: resolver, FenceInterval: fenceInterval})
	if err != nil {
		t.Fatal(err)
	}
	return handler, token, sandboxaccesssemantic.GrantedPath(grant, app)
}

func clientWithJar(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Jar: jar}
}

func exchange(t *testing.T, client *http.Client, endpoint, token, app string, status int) {
	t.Helper()
	payload, _ := json.Marshal(map[string]string{"token": token, "app": app})
	response, err := client.Post(endpoint+"/_session", "application/json", bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != status {
		t.Fatalf("exchange status=%d want=%d", response.StatusCode, status)
	}
}
