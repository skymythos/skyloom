package keymanagement

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCustomContract(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer token" {
			t.Error("missing bearer")
		}
		switch r.URL.Path {
		case "/capabilities":
			writeFixture(t, w, `{"version":"v1","operations":["credentials.ensure","credentials.lookup","credentials.set-status"]}`)
		case "/credentials/by-request/request_1":
			writeFixture(t, w, `{"key_id":"key-1","enabled":true}`)
		case "/credentials/ensure":
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if len(body) != 4 || body["installation_id"] != "installation" || body["gateway_id"] != "gateway" || body["subject_id"] != "subject" || body["request_id"] != "request_1" {
				t.Errorf("bad body: %v", body)
			}
			writeFixture(t, w, `{"key_id":"key-1","api_key":"key-secret","enabled":true}`)
		case "/credentials/status/key-1":
			writeFixture(t, w, `{"key_id":"key-1","enabled":false}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	b, err := NewCustom(Config{BaseURL: server.URL, Token: "token"}, "installation", "gateway", "subject")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err = b.Check(ctx); err != nil {
		t.Fatal(err)
	}
	k, err := b.Find(ctx, "request_1")
	if err != nil || k.ID != "key-1" || !k.Enabled {
		t.Fatalf("find: %+v %v", k, err)
	}
	k, err = b.Create(ctx, "request_1")
	if err != nil || k.Secret != "key-secret" {
		t.Fatalf("create: %+v %v", k, err)
	}
	again, err := b.Create(ctx, "request_1")
	if err != nil || again != k {
		t.Fatalf("replay: %+v %v", again, err)
	}
	if err = b.SetEnabled(ctx, k.ID, false); err != nil {
		t.Fatal(err)
	}
}
func TestCustomChecksAndFailures(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/capabilities":
			writeFixture(t, w, `{"version":"v1","operations":["credentials.ensure","credentials.lookup","credentials.set-status"]}`)
		case "/credentials/ensure":
			http.Error(w, "sensitive token", 500)
		case "/credentials/status/key":
			w.WriteHeader(204)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	draft, err := NewCustom(Config{BaseURL: server.URL, Token: "token"}, "i", "g", "")
	if err != nil {
		t.Fatal(err)
	}
	if err = draft.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err = draft.Create(context.Background(), "r"); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	b, err := NewCustom(Config{BaseURL: server.URL, Token: "token"}, "i", "g", "s")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = b.Create(context.Background(), "r"); !errors.Is(err, ErrOutcomeUnknown) {
		t.Fatal(err)
	}
	if _, err = b.Find(context.Background(), "unknown"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if err = b.SetEnabled(context.Background(), "key", false); err != nil {
		t.Fatal(err)
	}
	if _, err = b.Find(context.Background(), "../unsafe"); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if _, err = NewCustom(Config{BaseURL: "http://localhost:1234", Token: "token"}, "i", "g", "s"); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}
func TestCustomRejectsMismatchedStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { writeFixture(t, w, `{"key_id":"other","enabled":true}`) }))
	defer server.Close()
	b, err := NewCustom(Config{BaseURL: server.URL, Token: "token"}, "i", "g", "s")
	if err != nil {
		t.Fatal(err)
	}
	if err = b.SetEnabled(context.Background(), "key", true); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
}
