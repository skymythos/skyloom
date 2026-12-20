package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/mcp-gateway/internal/storage"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
)

const helloDocument = `{"openapi":"3.1.0","info":{"title":"test","version":"1"},"paths":{"/hello":{"get":{"operationId":"hello","responses":{"200":{"description":"ok"}}}}}}`

func TestDefinitionImmutableButHeaderRotationAllowed(t *testing.T) {
	s, _, _ := fixture(t)
	q := binding()
	p, err := s.Prepare(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*api.Source){
		func(v *api.Source) { v.URL = "http://other.test/mcp" },
		func(v *api.Source) { v.AllowedTools = []string{"write"} },
		func(v *api.Source) { v.Headers = map[string]string{"X-Other": "different"} },
	} {
		next := binding()
		change(&next.Source)
		if _, err = s.Prepare(t.Context(), next); !errors.Is(err, storage.ErrConflict) {
			t.Fatal("published definition mutated", err)
		}
	}
	q.Source.Headers["X-Api-Key"] = "rotated"
	if _, err = s.Prepare(t.Context(), q); err != nil {
		t.Fatal(err)
	}
	c, _, _ := s.load(t.Context(), p.ConnectionID)
	if c.Binding.Source.Headers["X-Api-Key"] != "rotated" || c.Binding.Source.URL != binding().Source.URL {
		t.Fatal("rotation lost definition")
	}
	a := api.Source{Auth: api.Authentication{Type: "oauth", OAuth: &api.OAuthConfig{ClientSecret: "old"}}}
	b := api.Source{Auth: api.Authentication{Type: "oauth", OAuth: &api.OAuthConfig{ClientSecret: "new"}}}
	if !sameDefinition(a, b) {
		t.Fatal("OAuth rotation classification")
	}
	q.Source.Auth = b.Auth
	q.Source.Headers = nil
	q.Version = "2.0.0"
	p, err = s.Prepare(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	previous := q
	q.Source.Auth = a.Auth
	if _, err = s.Prepare(t.Context(), q); err != nil {
		t.Fatal(err)
	}
	if status, err := s.authStatus(t.Context(), p.ConnectionID, q); err != nil || status != "authorization_required" {
		t.Fatal("new configuration reused a different grant", status, err)
	}
	if status, err := s.authStatus(t.Context(), p.ConnectionID, previous); err != nil || status != "revoked" {
		t.Fatal("rotation kept the old configuration authorized", status, err)
	}
}

func TestDocumentURLSnapshotsAndDoesNotReceiveCredentials(t *testing.T) {
	s, _, _ := fixture(t)
	s.config.Client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if len(r.Header.Values("Authorization")) != 0 || r.Header.Get("X-Api-Key") != "" {
			t.Error("API credential sent to definition URL")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(helloDocument))}, nil
	})}
	q := binding()
	q.Source.Type = "openapi"
	q.Source.URL = "https://api.test"
	q.Source.DocumentURL = "https://docs.test/openapi.yaml"
	q.Source.AllowedTools = nil
	p, err := s.Prepare(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	c, _, _ := s.load(t.Context(), p.ConnectionID)
	if c.Binding.Source.Document != helloDocument || c.Binding.Source.DocumentURL != "" {
		t.Fatal("mutable URL was not snapshotted")
	}
	q.Source.Document = "{}"
	if _, err = s.Prepare(t.Context(), q); !errors.Is(err, ErrInvalid) {
		t.Fatal("ambiguous definition source accepted", err)
	}
	if _, err = s.fetchDocument(t.Context(), "http://127.0.0.1/private"); err == nil {
		t.Fatal("loopback document URL accepted")
	}
	s.config.Client.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 302, Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	if _, err = s.fetchDocument(t.Context(), "https://docs.test"); !errors.Is(err, ErrUpstream) {
		t.Fatal(err)
	}
	s.config.Client.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(strings.Repeat("a", (2<<20)+1)))}, nil
	})
	if _, err = s.fetchDocument(t.Context(), "https://docs.test"); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}

func TestHTTPManagementOAuthAndFailureBoundaries(t *testing.T) {
	s, server, _ := fixture(t)
	p, err := s.Prepare(t.Context(), binding())
	if err != nil {
		t.Fatal(err)
	}
	for _, endpoint := range []string{"begin", "revoke"} {
		post(t, server.URL+"/v1/oauth/"+endpoint, `{"connectionId":"missing"}`, "Bearer "+s.config.ManagementToken, 404)
		post(t, server.URL+"/v1/oauth/"+endpoint, `{"connectionId":"`+p.ConnectionID+`"}`, "Bearer "+s.config.ManagementToken, 400)
	}
	post(t, server.URL+"/v1/oauth/complete", `{"state":"invalid","code":"x"}`, "Bearer "+s.config.ManagementToken, 400)
	post(t, server.URL+"/v1/policy", `{"connectionId":"missing","enabled":false}`, "Bearer "+s.config.ManagementToken, 404)
	post(t, server.URL+"/v1/call", `{"name":"","arguments":{}}`, "Bearer "+s.config.ManagementToken, 400)
	for _, path := range []string{"/healthz", "/readyz"} {
		res, e := http.Get(server.URL + path)
		if e != nil {
			t.Fatal(e)
		}
		_ = res.Body.Close()
		if res.StatusCode != 200 {
			t.Fatal(path, res.StatusCode)
		}
	}
	res, e := http.Get(p.URL)
	if e != nil {
		t.Fatal(e)
	}
	_ = res.Body.Close()
	if res.StatusCode != 403 {
		t.Fatal("missing lease accepted")
	}
	q := binding()
	q.Version = "oauth"
	q.Source.Headers = nil
	q.Source.Auth = api.Authentication{Type: "oauth", OAuth: &api.OAuthConfig{ClientID: "client"}}
	p, err = s.Prepare(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	post(t, server.URL+"/v1/oauth/revoke", `{"connectionId":"`+p.ConnectionID+`"}`, "Bearer "+s.config.ManagementToken, 200)
	if _, err = s.tools(t.Context(), p.ConnectionID); !errors.Is(err, ErrAuthorization) {
		t.Fatal("revoked connection allowed", err)
	}
	for _, err := range []error{ErrInvalid, ErrForbidden, ErrAuthorization, storage.ErrConflict, storage.ErrNotFound, ErrUpstream} {
		w := httptest.NewRecorder()
		writeFault(w, err)
		if w.Code < 400 || strings.Contains(w.Body.String(), "personal-secret") {
			t.Fatal("invalid fault")
		}
		if result, e := toolFailure(err); e != nil || !result.IsError {
			t.Fatal(result, e)
		}
	}
}

type failingStore struct{ err error }

func (f failingStore) Get(context.Context, string) (storage.Record, error) {
	return storage.Record{}, f.err
}
func (f failingStore) Put(context.Context, string, json.RawMessage, uint64) error { return f.err }

func TestStorageFailuresAreNotSuccessfulEmptyResults(t *testing.T) {
	s, _, _ := fixture(t)
	s.config.Store = failingStore{err: errors.New("database unavailable")}
	if _, err := s.Prepare(t.Context(), binding()); err == nil {
		t.Fatal("storage error swallowed")
	}
	w := httptest.NewRecorder()
	s.ready(w, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if w.Code != 502 {
		t.Fatal(w.Code)
	}
	if _, _, err := s.load(t.Context(), "missing"); err == nil {
		t.Fatal("storage error swallowed")
	}
	s.config.Store = storage.NewMemory()
	_ = s.config.Store.Put(t.Context(), "binding:broken", []byte(`{}`), 0)
	if _, err := s.policy(t.Context(), api.PolicyRequest{}); err == nil {
		t.Fatal("missing binding accepted")
	}
}

func TestNetworkPolicyAndResponseLimits(t *testing.T) {
	client := HTTPClient(mcpendpoint.Policy{AllowPlaintext: true})
	for _, address := range []string{"http://127.0.0.1:1", "http://169.254.169.254", "http://[::1]:1"} {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, address, nil)
		response, err := client.Do(req)
		if response != nil {
			_ = response.Body.Close()
		}
		if err == nil {
			t.Fatal("reserved address reached")
		}
	}
	transport := client.Transport.(*http.Transport)
	if _, err := transport.DialContext(t.Context(), "tcp", "invalid-address"); err == nil {
		t.Fatal("invalid dial accepted")
	}
	if _, err := transport.DialContext(t.Context(), "tcp", "bad\x00name:80"); err == nil {
		t.Fatal("unresolvable host accepted")
	}
	response := httptest.NewRecorder().Result()
	_ = response.Body.Close()
	b := &limitedBody{ReadCloser: io.NopCloser(bytes.NewBufferString("12345")), remaining: 3}
	if _, err := io.ReadAll(b); err == nil {
		t.Fatal("oversized stream accepted")
	}
	if _, err := New(Config{}); err == nil {
		t.Fatal("empty config accepted")
	}
	s, _, _ := fixture(t)
	cfg := s.config
	cfg.Client = nil
	if _, err := New(cfg); err != nil {
		t.Fatal(err)
	}
}

func TestDialValidatedAddressPrioritizesIPv4AndFallsBack(t *testing.T) {
	t.Parallel()
	policy := mcpendpoint.Policy{}
	v6 := netip.MustParseAddr("2606:4700:4700::1111")
	v4Fail := netip.MustParseAddr("93.184.216.34")
	v4OK := netip.MustParseAddr("93.184.216.35")

	var dialed []string
	clientConn, serverConn := net.Pipe()
	t.Cleanup(func() {
		_ = clientConn.Close()
		_ = serverConn.Close()
	})
	conn, err := dialValidatedAddress(
		t.Context(),
		policy,
		func(context.Context, string, string) ([]netip.Addr, error) {
			return []netip.Addr{v6, v4Fail, v4OK}, nil
		},
		func(_ context.Context, _, addr string) (net.Conn, error) {
			dialed = append(dialed, addr)
			if strings.HasPrefix(addr, "93.184.216.34:") {
				return nil, errors.New("connect timeout")
			}
			return clientConn, nil
		},
		"tcp",
		"mcp.example.test:443",
	)
	if err != nil || conn == nil {
		t.Fatalf("expected fallback connection, conn=%v err=%v", conn, err)
	}
	if len(dialed) != 2 || dialed[0] != "93.184.216.34:443" || dialed[1] != "93.184.216.35:443" {
		t.Fatalf("expected IPv4-first order and fallback, got %v", dialed)
	}

	// Any disallowed IP in DNS answer must block all dialing.
	dialed = nil
	if _, err := dialValidatedAddress(
		t.Context(),
		policy,
		func(context.Context, string, string) ([]netip.Addr, error) {
			return []netip.Addr{v4OK, netip.MustParseAddr("127.0.0.1")}, nil
		},
		func(_ context.Context, _, addr string) (net.Conn, error) {
			dialed = append(dialed, addr)
			return clientConn, nil
		},
		"tcp",
		"mcp.example.test:443",
	); !errors.Is(err, ErrInvalid) || len(dialed) != 0 {
		t.Fatalf("expected ErrInvalid with zero dial attempts, err=%v dialed=%v", err, dialed)
	}
}
