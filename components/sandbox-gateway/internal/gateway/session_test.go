package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	sandboxaccessv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/sandboxaccess/v1"
	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"
)

func TestIDERenewalValidatesOriginInputAndCurrentAuthorization(t *testing.T) {
	for _, test := range []struct {
		name          string
		status        int
		origin        string
		body          string
		missingCookie bool
		revoked       bool
	}{
		{name: "untrusted origin", origin: "https://attacker.example", status: http.StatusForbidden},
		{name: "invalid JSON", body: "{", status: http.StatusBadRequest},
		{name: "invalid token", body: `{"token":"bad","app":"agent"}`, status: http.StatusUnauthorized},
		{name: "missing cookie", missingCookie: true, status: http.StatusUnauthorized},
		{name: "revoked membership", revoked: true, status: http.StatusForbidden},
	} {
		t.Run(test.name, func(t *testing.T) {
			h, token, path := testHandler(t, "http://upstream.test", time.Second)
			server := httptest.NewServer(h)
			defer server.Close()
			client := clientWithJar(t)
			exchange(t, client, server.URL, token, "agent", http.StatusOK)
			grant := sessionGrant(t, h, client, server.URL+path)
			grant.GrantId = "fresh-grant"
			fresh, err := h.sealer.Seal(grant)
			if err != nil {
				t.Fatal(err)
			}
			payload, _ := json.Marshal(map[string]string{"token": fresh, "app": "agent"})
			if test.body != "" {
				payload = []byte(test.body)
			}
			if test.missingCookie {
				client = clientWithJar(t)
			}
			if test.revoked {
				h.resolver.(*fakeResolver).err = errors.New("membership revoked")
			}
			request, err := http.NewRequest(http.MethodPost, server.URL+path+"__fusion/session", bytes.NewReader(payload))
			if err != nil {
				t.Fatal(err)
			}
			request.Header.Set("Origin", test.origin)
			response, err := client.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = response.Body.Close() }()
			if response.StatusCode != test.status {
				t.Fatalf("status=%d want=%d", response.StatusCode, test.status)
			}
		})
	}
}

func echoServer(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		connection, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = connection.CloseNow() }()
		for {
			kind, data, readErr := connection.Read(r.Context())
			if readErr != nil {
				return
			}
			if connection.Write(r.Context(), kind, data) != nil {
				return
			}
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func sessionGrant(t *testing.T, h *Handler, client *http.Client, endpoint string) *sandboxaccessv1.SandboxAccessGrant {
	t.Helper()
	u, _ := url.Parse(endpoint)
	h.mu.Lock()
	defer h.mu.Unlock()
	return proto.Clone(h.sessions[client.Jar.Cookies(u)[0].Value].Grant).(*sandboxaccessv1.SandboxAccessGrant)
}

type sessionReply struct {
	cookie  string
	expires string
}

func postGrant(t *testing.T, h *Handler, client *http.Client, endpoint string, grant *sandboxaccessv1.SandboxAccessGrant, status int) sessionReply {
	t.Helper()
	token, err := h.sealer.Seal(grant)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]string{"token": token, "app": "agent", "target": grant.GetTarget()})
	response, err := client.Post(endpoint, "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != status {
		t.Fatalf("session status = %d, want %d", response.StatusCode, status)
	}
	if status != http.StatusOK {
		return sessionReply{}
	}
	var data map[string]string
	if err = json.NewDecoder(response.Body).Decode(&data); err != nil {
		t.Fatal(err)
	}
	return sessionReply{cookie: response.Cookies()[0].Value, expires: data["expiresAt"]}
}

func TestIDERenewalKeepsActiveSocketAndStillExpires(t *testing.T) {
	upstream := echoServer(t)
	h, token, path := testHandler(t, upstream.URL, 5*time.Millisecond)
	var minutes atomic.Int64
	h.now = func() time.Time { return time.Now().Add(time.Duration(minutes.Load()) * time.Minute) }
	server := httptest.NewServer(h)
	defer server.Close()
	client := clientWithJar(t)
	exchange(t, client, server.URL, token, "agent", http.StatusOK)
	u, _ := url.Parse(server.URL + path)
	cookie := client.Jar.Cookies(u)[0]
	connection, handshake, err := websocket.Dial(t.Context(), "ws"+strings.TrimPrefix(server.URL, "http")+path+"socket", &websocket.DialOptions{HTTPHeader: http.Header{"Cookie": {cookie.String()}}})
	if handshake != nil && handshake.Body != nil {
		defer func() { _ = handshake.Body.Close() }()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = connection.CloseNow() }()
	grant := sessionGrant(t, h, client, server.URL+path)
	grant.GrantId = "fresh-grant"
	grant.ExpiresAtUnixMillis = time.Now().Add(10 * time.Minute).UnixMilli()
	response := postGrant(t, h, client, server.URL+path+"__fusion/session", grant, http.StatusOK)
	if response.cookie != cookie.Value {
		t.Fatal("renewal replaced the active session")
	}
	if response.expires == "" {
		t.Fatal("missing actual deadline")
	}
	minutes.Store(6)
	time.Sleep(20 * time.Millisecond)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err = connection.Write(ctx, websocket.MessageText, []byte("past original deadline")); err != nil {
		t.Fatal(err)
	}
	if _, data, readErr := connection.Read(ctx); readErr != nil || string(data) != "past original deadline" {
		t.Fatalf("renewed socket: %s %v", data, readErr)
	}
	postGrant(t, h, client, server.URL+path+"__fusion/session", grant, http.StatusUnauthorized)
	minutes.Store(11)
	if _, _, err = connection.Read(ctx); websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
		t.Fatalf("expired socket = %v", err)
	}
}

func TestIDERenewalRejectsScopeChangesWithoutConsumingGrant(t *testing.T) {
	for _, change := range []struct {
		name  string
		apply func(*sandboxaccessv1.SandboxAccessGrant)
	}{
		{"subject", func(g *sandboxaccessv1.SandboxAccessGrant) { g.SubjectId = "other" }},
		{"workspace", func(g *sandboxaccessv1.SandboxAccessGrant) { g.WorkspaceId = "other" }},
		{"task", func(g *sandboxaccessv1.SandboxAccessGrant) { g.TaskId = "other" }},
		{"generation", func(g *sandboxaccessv1.SandboxAccessGrant) { g.RuntimeGeneration++ }},
		{"attempt", func(g *sandboxaccessv1.SandboxAccessGrant) { g.Target = "g/1/worknodes/code/attempts/2/" }},
	} {
		t.Run(change.name, func(t *testing.T) {
			h, token, path := testHandler(t, "http://upstream.test", time.Second)
			server := httptest.NewServer(h)
			defer server.Close()
			client := clientWithJar(t)
			exchange(t, client, server.URL, token, "agent", http.StatusOK)
			grant := sessionGrant(t, h, client, server.URL+path)
			grant.GrantId = "fresh-grant"
			change.apply(grant)
			postGrant(t, h, client, server.URL+path+"__fusion/session", grant, http.StatusForbidden)
			if _, used := h.exchanged[grant.GetGrantId()]; used {
				t.Fatal("rejected grant consumed")
			}
		})
	}
}

func TestIDEExpiredSessionAllowsFreshExchange(t *testing.T) {
	h, token, path := testHandler(t, "http://upstream.test", time.Second)
	server := httptest.NewServer(h)
	defer server.Close()
	client := clientWithJar(t)
	exchange(t, client, server.URL, token, "agent", http.StatusOK)
	grant := sessionGrant(t, h, client, server.URL+path)
	grant.GrantId = "fresh-grant"
	grant.ExpiresAtUnixMillis = time.Now().Add(10 * time.Minute).UnixMilli()
	h.now = func() time.Time { return time.Now().Add(6 * time.Minute) }
	postGrant(t, h, client, server.URL+path+"__fusion/session", grant, http.StatusUnauthorized)
	postGrant(t, h, client, server.URL+"/_session", grant, http.StatusOK)
}
