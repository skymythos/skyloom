package sandboxsubscription

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func codexJSONResponse(status int, value any) *http.Response {
	body, _ := json.Marshal(value)
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(string(body))), Header: make(http.Header)}
}

func codexIDToken(t *testing.T, key *rsa.PrivateKey, clientID, nonce string) string {
	t.Helper()
	header, _ := json.Marshal(map[string]any{"alg": "RS256", "kid": "test-key"})
	claims, _ := json.Marshal(map[string]any{"iss": "https://auth.openai.com", "sub": "acct-user-1", "aud": clientID, "nonce": nonce, "exp": time.Now().Add(time.Hour).Unix()})
	enc := base64.RawURLEncoding.EncodeToString
	signed := enc(header) + "." + enc(claims)
	digest := sha256.Sum256([]byte(signed))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return signed + "." + enc(sig)
}

type codexMockUpstream struct {
	mu      sync.Mutex
	nonce   string
	revoked bool
	key     *rsa.PrivateKey
}

func newCodexMockUpstream(t *testing.T) *codexMockUpstream {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return &codexMockUpstream{key: key}
}

func (m *codexMockUpstream) setNonce(v string) {
	m.mu.Lock()
	m.nonce = v
	m.mu.Unlock()
}

func (m *codexMockUpstream) transport(t *testing.T) http.RoundTripper {
	t.Helper()
	return roundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/accounts/oauth/token":
			m.mu.Lock()
			nonce := m.nonce
			m.mu.Unlock()
			return codexJSONResponse(200, map[string]any{
				"access_token": "acct-access", "refresh_token": "acct-refresh",
				"id_token": codexIDToken(t, m.key, "oaiapp_sandbox", nonce),
				"scope":    "openid chatgpt.tokens.use.direct", "token_type": "Bearer", "expires_in": 3600,
			}), nil
		case "/.well-known/jwks.json":
			e := base64.RawURLEncoding.EncodeToString([]byte{1, 0, 1})
			n := base64.RawURLEncoding.EncodeToString(m.key.N.Bytes())
			return codexJSONResponse(200, map[string]any{"keys": []any{map[string]any{"kid": "test-key", "kty": "RSA", "use": "sig", "n": n, "e": e}}}), nil
		case "/.well-known/openid-configuration":
			return codexJSONResponse(200, map[string]any{"revocation_endpoint": "https://auth.openai.com/api/accounts/oauth/revoke"}), nil
		case "/api/accounts/oauth/revoke":
			m.mu.Lock()
			m.revoked = true
			m.mu.Unlock()
			return codexJSONResponse(200, map[string]any{}), nil
		case "/v1/models":
			return codexJSONResponse(200, map[string]any{"models": []any{
				map[string]any{"slug": "gpt-6.1-sol", "display_name": "GPT 6.1 Sol", "visibility": "list"},
			}}), nil
		case "/v1/responses", "/responses":
			if req.Header.Get("Authorization") != "Bearer acct-access" || req.Header.Get("Originator") != "skybot_subscription" {
				return codexJSONResponse(401, map[string]any{"error": "unauthorized"}), nil
			}
			body, _ := io.ReadAll(req.Body)
			if !strings.Contains(string(body), `"tools"`) {
				t.Errorf("tools missing in upstream payload: %s", body)
			}
			res := &http.Response{
				StatusCode: 200,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       io.NopCloser(strings.NewReader("data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n")),
			}
			return res, nil
		default:
			return codexJSONResponse(404, nil), nil
		}
	})
}

func newCodexFixture(t *testing.T, root string, mock *codexMockUpstream) *Codex {
	t.Helper()
	c := NewCodex(root)
	c.binary = fakeCodexBinary(t, 0700)
	c.transport = mock.transport(t)
	c.upstreamOrigin = "https://api.openai.com/v1"
	t.Cleanup(c.Close)
	return c
}

func TestCodexSIWCLifecyclePersistenceAndProxy(t *testing.T) {
	root := filepath.Join(t.TempDir(), "codex")
	mock := newCodexMockUpstream(t)
	c := newCodexFixture(t, root, mock)

	pending, err := c.Start(t.Context(), "owner")
	if err != nil || pending.State != "pending" || pending.AuthorizationURL == "" {
		t.Fatalf("start %+v %v", pending, err)
	}
	parsed, err := url.Parse(pending.AuthorizationURL)
	if err != nil {
		t.Fatal(err)
	}
	mock.setNonce(parsed.Query().Get("nonce"))
	state := parsed.Query().Get("state")

	again, err := c.Start(t.Context(), "owner")
	if err != nil || again.AuthorizationURL != pending.AuthorizationURL {
		t.Fatalf("repeated start %+v %v", again, err)
	}
	if _, err := c.Status(t.Context(), "other"); err == nil {
		t.Fatal("owner mismatch accepted")
	}

	if bad, err := c.Complete(t.Context(), "owner", "http://127.0.0.1:1455/auth/callback?code=c1&client_id=oaiapp_sandbox&state=wrong"); !errors.Is(err, ErrInvalidCallback) || bad.State != "pending" {
		t.Fatalf("wrong state broke pending session: %+v %v", bad, err)
	}

	callback := "http://127.0.0.1:1455/auth/callback?code=code-1&client_id=oaiapp_sandbox&state=" + url.QueryEscape(state)
	connected, err := c.Complete(t.Context(), "owner", callback)
	if err != nil || connected.State != "connected" || connected.Revision == "" || len(connected.Models) != 1 || connected.Models[0].ID != "gpt-6.1-sol" {
		t.Fatalf("complete failed: %+v %v", connected, err)
	}

	// Verify persistence across sandbox process restart.
	restarted := newCodexFixture(t, root, mock)
	restored, err := restarted.Status(t.Context(), "owner")
	if err != nil || restored.State != "connected" || restored.Revision != connected.Revision || len(restored.Models) != 1 {
		t.Fatalf("restart did not restore subscription: %+v %v", restored, err)
	}

	cmd, err := restarted.Command()
	if err != nil || !slices.ContainsFunc(cmd.Env, func(e string) bool { return strings.HasPrefix(e, "SKYBOT_CODEX_LOCAL_TOKEN=") }) {
		t.Fatalf("terminal command missing proxy token: %#v %v", cmd, err)
	}
	cfgBytes, err := os.ReadFile(filepath.Join(root, "config", "config.toml"))
	if err != nil || !strings.Contains(string(cfgBytes), "openai_chatgpt_plan") {
		t.Fatalf("codex terminal config missing plan provider: %v %s", err, cfgBytes)
	}

	baseURL, turnToken, release, err := restarted.IssueSessionRoute(t.Context(), "owner", restored.Revision, "gpt-6.1-sol")
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, baseURL+"/responses", strings.NewReader(`{"model":"gpt-6.1-sol","tools":[{"type":"function","name":"bash"}],"input":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Authorization", "Bearer "+turnToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "response.completed") {
		t.Fatalf("proxy response %d: %s", resp.StatusCode, body)
	}

	release()
	req2, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, baseURL+"/responses", strings.NewReader(`{"model":"gpt-6.1-sol","input":"hi"}`))
	req2.Header.Set("Authorization", "Bearer "+turnToken)
	resp2, err := (&http.Client{}).Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp2.Body.Close()
	if resp2.StatusCode != http.StatusUnauthorized {
		t.Fatalf("released turn token still worked: %d", resp2.StatusCode)
	}

	lateCancel, err := restarted.Cancel(t.Context(), "owner")
	if err != nil || lateCancel.State != "connected" {
		t.Fatalf("late cancel disconnected account: %+v %v", lateCancel, err)
	}

	loggedOut, err := restarted.Logout(t.Context(), "owner")
	if err != nil || loggedOut.State != "signed_out" {
		t.Fatalf("logout %+v %v", loggedOut, err)
	}
	if !mock.revoked {
		t.Fatal("logout did not attempt remote revocation")
	}
	if _, err := os.Stat(filepath.Join(root, "siwc")); !os.IsNotExist(err) {
		t.Fatalf("logout left siwc directory: %v", err)
	}
}

func TestCodexCancelClearsPendingAndAllowsRestart(t *testing.T) {
	root := filepath.Join(t.TempDir(), "codex")
	c := newCodexFixture(t, root, newCodexMockUpstream(t))

	first, err := c.Start(t.Context(), "owner")
	if err != nil || first.State != "pending" {
		t.Fatalf("start %+v %v", first, err)
	}
	canceled, err := c.Cancel(t.Context(), "owner")
	if err != nil || canceled.State != "signed_out" {
		t.Fatalf("cancel %+v %v", canceled, err)
	}
	second, err := c.Start(t.Context(), "owner")
	if err != nil || second.State != "pending" || second.AuthorizationURL == first.AuthorizationURL {
		t.Fatalf("restart after cancel %+v %v", second, err)
	}
}
