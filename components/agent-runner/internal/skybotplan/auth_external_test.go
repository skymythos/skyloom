package skybotplan

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
)

func TestExternalAuthorizationRoundTripAndPersistence(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	auth, err := NewAuthorization(dir)
	if err != nil {
		t.Fatal(err)
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	var nonce string
	transport := transportFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/accounts/oauth/token":
			if err := req.ParseForm(); err != nil {
				return nil, err
			}
			if req.Form.Get("client_id") != "oaiapp_ext" || req.Form.Get("redirect_uri") != "http://127.0.0.1:1455/auth/callback" || req.Form.Get("code_verifier") == "" {
				t.Errorf("unexpected token form: %v", req.Form)
			}
			return jsonResponse(200, map[string]any{
				"access_token": "tok-access", "refresh_token": "tok-refresh",
				"id_token": signIDToken(t, key, "oaiapp_ext", nonce), "scope": "openid " + planScope,
				"token_type": "Bearer", "expires_in": 3600,
			}), nil
		case "/.well-known/jwks.json":
			e := base64.RawURLEncoding.EncodeToString([]byte{1, 0, 1})
			n := base64.RawURLEncoding.EncodeToString(key.N.Bytes())
			return jsonResponse(200, map[string]any{"keys": []any{map[string]any{"kid": "test-key", "kty": "RSA", "use": "sig", "n": n, "e": e}}}), nil
		case "/v1/models":
			if req.Header.Get("Authorization") != "Bearer tok-access" || req.Header.Get("Originator") != applicationName {
				t.Errorf("unexpected models headers: %v", req.Header)
			}
			return jsonResponse(200, map[string]any{"models": []any{map[string]any{"slug": "gpt-6.1-sol", "display_name": "GPT 6.1 Sol", "visibility": "list"}}}), nil
		default:
			return jsonResponse(404, nil), nil
		}
	})
	auth.SetTransport(transport)

	attempt, authorizeURL, err := auth.BeginExternal(t.Context(), "http://127.0.0.1:1455/auth/callback")
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(authorizeURL)
	if err != nil {
		t.Fatal(err)
	}
	nonce = parsed.Query().Get("nonce")
	state := parsed.Query().Get("state")

	wrongState, _ := url.Parse("http://127.0.0.1:1455/auth/callback?code=abc&client_id=oaiapp_ext&state=wrong")
	if err := auth.CompleteExternal(t.Context(), attempt, wrongState); !errors.Is(err, ErrExternalCallbackMismatch) {
		t.Fatalf("expected mismatch error, got %v", err)
	}
	wrongPort, _ := url.Parse("http://127.0.0.1:9999/auth/callback?code=abc&client_id=oaiapp_ext&state=" + state)
	if err := auth.CompleteExternal(t.Context(), attempt, wrongPort); !errors.Is(err, ErrExternalCallbackMismatch) {
		t.Fatalf("expected port mismatch, got %v", err)
	}

	validCallback, _ := url.Parse("http://127.0.0.1:1455/auth/callback?code=abc&client_id=oaiapp_ext&state=" + url.QueryEscape(state))
	if err := auth.CompleteExternal(t.Context(), attempt, validCallback); err != nil {
		t.Fatal(err)
	}

	reloaded, err := NewAuthorization(dir)
	if err != nil {
		t.Fatal(err)
	}
	reloaded.SetTransport(transport)
	subject, ok, err := reloaded.AccountSubject()
	if err != nil || !ok || subject != "subject" {
		t.Fatalf("AccountSubject = (%q, %t, %v)", subject, ok, err)
	}
	models, err := Models(t.Context(), reloaded)
	if err != nil || len(models) != 1 || models[0].ID != "gpt-6.1-sol" {
		t.Fatalf("Models = (%+v, %v)", models, err)
	}
}

func TestPrepareAndForwardAgentSubscriptionResponsesPreservesTools(t *testing.T) {
	raw := `{
		"model": "gpt-6.1-sol",
		"store": true,
		"stream": false,
		"tools": [{"type":"function","name":"read_file"}],
		"tool_choice": "auto",
		"parallel_tool_calls": true,
		"input": [
			{"type":"additional_tools","tools":[]},
			{"type":"message","role":"system","content":"sys"},
			{"type":"function_call","call_id":"c1","name":"read_file","arguments":"{}"},
			{"type":"function_call_output","call_id":"c1","output":"ok"}
		]
	}`
	prepared, err := PrepareAgentSubscriptionResponses(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(prepared, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["store"] != false || decoded["stream"] != true {
		t.Fatalf("store/stream not enforced: %+v", decoded)
	}
	if decoded["tool_choice"] != "auto" || decoded["parallel_tool_calls"] != true {
		t.Fatalf("tool flags dropped: %+v", decoded)
	}
	items := decoded["input"].([]any)
	if len(items) != 3 || items[0].(map[string]any)["role"] != "developer" || items[1].(map[string]any)["type"] != "function_call" || items[2].(map[string]any)["type"] != "function_call_output" {
		t.Fatalf("unexpected prepared input items: %+v", items)
	}

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/responses" || r.Header.Get("Authorization") != "Bearer sub-token" || r.Header.Get("Originator") != applicationName {
			t.Errorf("unexpected upstream request: %s %v", r.URL.Path, r.Header)
		}
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), `"function_call_output"`) {
			t.Errorf("tool output stripped from body: %s", body)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n")
	}))
	defer upstream.Close()

	rec := httptest.NewRecorder()
	ForwardSubscriptionResponses(t.Context(), rec, prepared, upstream.Client(), upstream.URL, "sub-token")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "response.completed") {
		t.Fatalf("unexpected proxy response %d: %s", rec.Code, rec.Body.String())
	}
}
