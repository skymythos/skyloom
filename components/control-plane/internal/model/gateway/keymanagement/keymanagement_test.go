package keymanagement

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSaaSLifecycle(t *testing.T) {
	for _, provider := range []string{"openrouter", "llmgateway"} {
		t.Run(provider, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer secret" {
					t.Error("missing auth")
				}
				switch {
				case r.Method == "POST" && provider == "openrouter":
					writeFixture(t, w, `{"data":{"hash":"h","name":"tag","workspace_id":"w","disabled":false},"key":"plain"}`)
				case r.Method == "POST":
					writeFixture(t, w, `{"apiKey":{"id":"ak","token":"plain","description":"tag","projectId":"w","status":"active"}}`)
				case r.Method == "PATCH":
					writeFixture(t, w, `{}`)
				case provider == "openrouter" && r.URL.Query().Get("offset") == "0":
					writeFixture(t, w, `{"data":[{"hash":"h","name":"tag","workspace_id":"w","disabled":false}]}`)
				case provider == "openrouter":
					writeFixture(t, w, `{"data":[]}`)
				default:
					writeFixture(t, w, `{"apiKeys":[{"id":"ak","description":"tag","projectId":"w","status":"active"}]}`)
				}
			}))
			defer server.Close()
			b, err := New(Config{Provider: provider, BaseURL: server.URL, Token: "secret", Scope: "w"})
			if err != nil {
				t.Fatal(err)
			}
			k, err := b.Find(context.Background(), "tag")
			if err != nil || !k.Enabled {
				t.Fatalf("find: %+v %v", k, err)
			}
			k, err = b.Create(context.Background(), "tag")
			if err != nil || k.Secret != "plain" {
				t.Fatalf("create: %+v %v", k, err)
			}
			if err = b.SetEnabled(context.Background(), k.ID, false); err != nil {
				t.Fatal(err)
			}
		})
	}
}
func TestUserLifecycle(t *testing.T) {
	for _, provider := range []string{"new-api", "one-api"} {
		t.Run(provider, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == "PUT":
					writeFixture(t, w, `{"success":true}`)
				case r.Method == "POST" && r.URL.Path == "/api/token/1/key":
					writeFixture(t, w, `{"success":true,"data":{"key":"value"}}`)
				case r.Method == "POST" && provider == "one-api":
					writeFixture(t, w, `{"success":true,"data":{"id":1,"key":"value","status":1}}`)
				case r.Method == "POST":
					writeFixture(t, w, `{"success":true}`)
				case r.URL.Path == "/api/token/1":
					writeFixture(t, w, `{"success":true,"data":{"id":1,"key":"value"}}`)
				case provider == "new-api":
					writeFixture(t, w, `{"success":true,"data":{"items":[{"id":1,"name":"tag","status":1}],"total":1}}`)
				case r.URL.Query().Get("p") == "0":
					writeFixture(t, w, `{"success":true,"data":[{"id":1,"name":"tag","status":1}]}`)
				default:
					writeFixture(t, w, `{"success":true,"data":[]}`)
				}
			}))
			defer server.Close()
			b, err := New(Config{Provider: provider, BaseURL: server.URL, Token: "secret", Quota: 10})
			if err != nil {
				t.Fatal(err)
			}
			k, err := b.Find(context.Background(), "tag")
			if err != nil || k.ID != "1" {
				t.Fatalf("find: %+v %v", k, err)
			}
			secret, err := b.(Revealer).Reveal(context.Background(), k.ID)
			if err != nil || secret != "sk-value" {
				t.Fatalf("reveal %q %v", secret, err)
			}
			if _, err = b.Create(context.Background(), "tag"); err != nil {
				t.Fatal(err)
			}
			if err = b.SetEnabled(context.Background(), "1", false); err != nil {
				t.Fatal(err)
			}
		})
	}
}
func TestFailureBoundaries(t *testing.T) {
	if _, err := New(Config{Provider: "openrouter", BaseURL: "http://example.com", Token: "x"}); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			http.Error(w, "secret", 500)
			return
		}
		writeFixture(t, w, `{"apiKeys":[{"id":"1","description":"tag","projectId":"p","status":"active"},{"id":"2","description":"tag","projectId":"p","status":"inactive"}]}`)
	}))
	defer server.Close()
	b, _ := New(Config{Provider: "llmgateway", BaseURL: server.URL, Token: "x", Scope: "p"})
	if _, err := b.Find(context.Background(), "tag"); !errors.Is(err, ErrAmbiguous) {
		t.Fatal(err)
	}
	if _, err := b.Create(context.Background(), "tag"); !errors.Is(err, ErrOutcomeUnknown) {
		t.Fatal(err)
	}
}

func TestRedirectAndMalformedResponse(t *testing.T) {
	var followed bool
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { followed = true }))
	defer target.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	b, err := New(Config{Provider: "openrouter", BaseURL: server.URL, Token: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = b.Create(context.Background(), "tag"); !errors.Is(err, ErrOutcomeUnknown) {
		t.Fatal(err)
	}
	if followed {
		t.Fatal("redirect followed")
	}
}
func TestIncompleteNewAPIPagination(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeFixture(t, w, `{"success":true,"data":{"items":[{"id":1,"name":"other","status":1}],"total":101}}`)
	}))
	defer server.Close()
	b, err := New(Config{Provider: "new-api", BaseURL: server.URL, Token: "secret", Quota: 5})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = b.Find(context.Background(), "tag"); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
}
func TestCredentialsAreNotReturnedInErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "secret", http.StatusForbidden) }))
	defer server.Close()
	b, err := New(Config{Provider: "openrouter", BaseURL: server.URL, Token: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	if err = b.Check(context.Background()); !errors.Is(err, ErrUnauthenticated) || strings.Contains(err.Error(), "secret") {
		t.Fatal(err)
	}
}

func TestNativeScopeAndPathBoundaries(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			writeFixture(t, w, `{"apiKey":{"id":"ak_1","token":"token","description":"tag","projectId":"other","status":"active"}}`)
			return
		}
		writeFixture(t, w, `{"apiKeys":[{"id":"ak_1","description":"tag","projectId":"other","status":"active"}]}`)
	}))
	defer server.Close()
	b, err := New(Config{Provider: "llmgateway", BaseURL: server.URL, Token: "token", Scope: "expected"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = b.Find(context.Background(), "tag"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("scope mismatch: %v", err)
	}
	if _, err = b.Create(context.Background(), "tag"); !errors.Is(err, ErrOutcomeUnknown) {
		t.Fatalf("creation scope: %v", err)
	}
	if err = b.SetEnabled(context.Background(), "../escape", true); !errors.Is(err, ErrInvalid) {
		t.Fatalf("path: %v", err)
	}
}
func TestNativeAuthenticationHeaders(t *testing.T) {
	for _, provider := range []string{"one-api", "new-api"} {
		t.Run(provider, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer access-token" {
					t.Errorf("incorrect authorization")
				}
				if provider == "new-api" {
					writeFixture(t, w, `{"success":true,"data":{"items":[],"total":0}}`)
				} else {
					writeFixture(t, w, `{"success":true,"data":[]}`)
				}
			}))
			defer server.Close()
			b, err := New(Config{Provider: provider, BaseURL: server.URL, Token: "access-token", Quota: 1})
			if err != nil {
				t.Fatal(err)
			}
			if err = b.Check(context.Background()); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func writeFixture(t *testing.T, w http.ResponseWriter, body string) {
	t.Helper()
	if _, err := w.Write([]byte(body)); err != nil {
		t.Errorf("write fixture: %v", err)
	}
}
