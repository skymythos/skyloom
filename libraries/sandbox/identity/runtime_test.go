package sandboxidentity

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func testBootstrapKey() []byte { return bytes.Repeat([]byte{0x51}, 32) }

func newTestRuntime(t *testing.T, identity Identity, root []byte) *Runtime {
	t.Helper()
	runtime, err := NewRuntime(identity, root, testBootstrapKey())
	if err != nil {
		t.Fatal(err)
	}
	return runtime
}

func bootstrapRequest(runtime *Runtime, method, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, BootstrapPath, strings.NewReader(body))
	response := httptest.NewRecorder()
	runtime.Handler().ServeHTTP(response, request)
	return response
}

func runtimeCSR(t *testing.T, runtime *Runtime) []byte {
	t.Helper()
	response := bootstrapRequest(runtime, http.MethodGet, "")
	if response.Code != http.StatusOK {
		t.Fatalf("CSR HTTP %d: %s", response.Code, response.Body.String())
	}
	var payload struct {
		CSRPEM string `json:"csrPEM"`
		Proof  string `json:"proof"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if !VerifyCSRProof(testBootstrapKey(), runtime.identity, []byte(payload.CSRPEM), payload.Proof) {
		t.Fatal("runtime CSR proof verification failed")
	}
	return []byte(payload.CSRPEM)
}

func installationJSON(t *testing.T, certificate []byte) string {
	t.Helper()
	payload, err := json.Marshal(map[string]string{"certificatePEM": string(certificate)})
	if err != nil {
		t.Fatal(err)
	}
	return string(payload)
}

func issueRuntimeCertificate(t *testing.T, authority *Authority, runtime *Runtime, identity Identity, now time.Time, ttl time.Duration) []byte {
	t.Helper()
	cert, err := authority.IssueCSR(runtimeCSR(t, runtime), identity, []net.IP{net.ParseIP("127.0.0.1")}, ttl, now)
	if err != nil {
		t.Fatal(err)
	}
	return cert
}

func TestRuntimeRejectsInvalidConstruction(t *testing.T) {
	fixture := newTLSFixture(t)
	if _, err := NewRuntime(fixture.identity, fixture.root, nil); err == nil {
		t.Error("accepted missing bootstrap key")
	}
	if _, err := NewRuntime(fixture.identity, nil, testBootstrapKey()); err == nil {
		t.Error("accepted missing trusted root")
	}
	for _, identity := range []Identity{{}, {Kind: "control-plane", ID: "cp", Generation: 1}} {
		if _, err := NewRuntime(identity, fixture.root, testBootstrapKey()); err == nil {
			t.Errorf("accepted invalid runtime identity %+v", identity)
		}
	}
}

func TestRuntimePublicBootstrapHTTPHasFixedCSRAndIdentityBoundProof(t *testing.T) {
	fixture := newTLSFixture(t)
	runtime := newTestRuntime(t, fixture.identity, fixture.root)
	server := httptest.NewServer(runtime.Handler())
	t.Cleanup(server.Close)
	var first string
	for range 2 {
		response, err := server.Client().Get(server.URL + BootstrapPath)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(response.Body)
		if closeErr := response.Body.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
		if err != nil {
			t.Fatal(err)
		}
		if response.StatusCode != http.StatusOK || response.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("unexpected CSR response: %d", response.StatusCode)
		}
		var payload map[string]string
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Fatal(err)
		}
		if len(payload) != 2 || !strings.Contains(payload["csrPEM"], "CERTIFICATE REQUEST") || strings.Contains(string(body), "PRIVATE KEY") {
			t.Fatalf("CSR response exposes unexpected data: %v", payload)
		}
		if !VerifyCSRProof(testBootstrapKey(), fixture.identity, []byte(payload["csrPEM"]), payload["proof"]) {
			t.Fatal("invalid bootstrap proof")
		}
		if first != "" && first != payload["csrPEM"] {
			t.Fatal("runtime changed CSR between requests")
		}
		first = payload["csrPEM"]
	}
	other := newTestRuntime(t, runtime.identity, fixture.root)
	if string(runtimeCSR(t, other)) == first {
		t.Fatal("independent runtimes share their private key")
	}
}

func TestRuntimeRejectsInvalidBootstrapRequests(t *testing.T) {
	fixture := newTLSFixture(t)
	runtime := newTestRuntime(t, fixture.identity, fixture.root)
	cert := issueRuntimeCertificate(t, fixture.authority, runtime, fixture.identity, fixture.now, time.Hour)
	valid := installationJSON(t, cert)
	for _, tc := range []struct {
		name, method, body string
		status             int
	}{
		{"wrong method", http.MethodPost, "", http.StatusMethodNotAllowed},
		{"invalid JSON", http.MethodPut, "{", http.StatusBadRequest},
		{"empty JSON", http.MethodPut, "{}", http.StatusBadRequest},
		{"null JSON", http.MethodPut, "null", http.StatusBadRequest},
		{"private key field", http.MethodPut, `{"keyPEM":"forbidden"}`, http.StatusBadRequest},
		{"root replacement field", http.MethodPut, `{"rootPEM":"forbidden"}`, http.StatusBadRequest},
		{"multiple values", http.MethodPut, valid + " {}", http.StatusBadRequest},
		{"trailing junk", http.MethodPut, valid + " !", http.StatusBadRequest},
		{"oversized JSON", http.MethodPut, `{"certificatePEM":"` + strings.Repeat("a", maxBootstrapBodyBytes) + `"}`, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := bootstrapRequest(runtime, tc.method, tc.body)
			if response.Code != tc.status {
				t.Fatalf("got HTTP %d, want %d: %s", response.Code, tc.status, response.Body.String())
			}
			if _, err := runtime.TLSConfig().GetConfigForClient(nil); err == nil {
				t.Fatal("rejected request installed TLS state")
			}
		})
	}
	request := httptest.NewRequest(http.MethodGet, "/wrong-path", nil)
	response := httptest.NewRecorder()
	runtime.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusNotFound {
		t.Fatalf("wrong path returned HTTP %d", response.Code)
	}
}

func TestRuntimeRejectsWrongCertificatesAndPreservesInstalledState(t *testing.T) {
	fixture := newTLSFixture(t)
	runtime := newTestRuntime(t, fixture.identity, fixture.root)
	cert := issueRuntimeCertificate(t, fixture.authority, runtime, fixture.identity, fixture.now, time.Hour)
	if response := bootstrapRequest(runtime, http.MethodPut, installationJSON(t, cert)); response.Code != http.StatusNoContent {
		t.Fatalf("initial installation failed: %s", response.Body.String())
	}
	original, err := runtime.TLSConfig().GetConfigForClient(nil)
	if err != nil {
		t.Fatal(err)
	}
	otherCA, _ := testAuthority(t)
	wrongID := fixture.identity
	wrongID.ID = "other-job"
	oldGeneration := fixture.identity
	oldGeneration.Generation--
	futureGeneration := fixture.identity
	futureGeneration.Generation++
	cases := []struct {
		name string
		cert []byte
	}{
		{"wrong key", fixture.server},
		{"wrong identity", issueRuntimeCertificate(t, fixture.authority, runtime, wrongID, fixture.now, time.Hour)},
		{"old generation", issueRuntimeCertificate(t, fixture.authority, runtime, oldGeneration, fixture.now, time.Hour)},
		{"future generation", issueRuntimeCertificate(t, fixture.authority, runtime, futureGeneration, fixture.now, time.Hour)},
		{"wrong root", issueRuntimeCertificate(t, otherCA, runtime, fixture.identity, fixture.now, time.Hour)},
		{"expired", issueRuntimeCertificate(t, fixture.authority, runtime, fixture.identity, fixture.now.Add(-2*time.Hour), time.Hour)},
		{"future certificate", issueRuntimeCertificate(t, fixture.authority, runtime, fixture.identity, fixture.now.Add(time.Hour), time.Hour)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			response := bootstrapRequest(runtime, http.MethodPut, installationJSON(t, tc.cert))
			if response.Code != http.StatusBadRequest {
				t.Fatalf("accepted invalid certificate: %d %s", response.Code, response.Body.String())
			}
			current, err := runtime.TLSConfig().GetConfigForClient(nil)
			if err != nil || current != original {
				t.Fatalf("failed installation changed current TLS snapshot: %v", err)
			}
		})
	}
	if err := requestTLS(t, startTLSServer(t, runtime.TLSConfig()).URL, mustClientConfig(t, fixture)); err != nil {
		t.Fatalf("failed install disrupted working TLS: %v", err)
	}
}

func mustClientConfig(t *testing.T, fixture tlsFixture) *tls.Config {
	t.Helper()
	_, client := fixture.configs(t)
	return client
}

func TestRuntimeConcurrentCertificateRenewal(t *testing.T) {
	fixture := newTLSFixture(t)
	runtime := newTestRuntime(t, fixture.identity, fixture.root)
	cert := issueRuntimeCertificate(t, fixture.authority, runtime, fixture.identity, fixture.now, time.Hour)
	if response := bootstrapRequest(runtime, http.MethodPut, installationJSON(t, cert)); response.Code != http.StatusNoContent {
		t.Fatal(response.Body.String())
	}
	previous, err := runtime.TLSConfig().GetConfigForClient(nil)
	if err != nil {
		t.Fatal(err)
	}
	renewed := issueRuntimeCertificate(t, fixture.authority, runtime, fixture.identity, fixture.now, 2*time.Hour)
	body := installationJSON(t, renewed)
	server := startTLSServer(t, runtime.TLSConfig())
	client := mustClientConfig(t, fixture)
	var workers sync.WaitGroup
	for range 3 {
		workers.Go(func() {
			for range 5 {
				if response := bootstrapRequest(runtime, http.MethodPut, body); response.Code != http.StatusNoContent {
					t.Errorf("renewal failed: %s", response.Body.String())
				}
			}
		})
		workers.Go(func() {
			for range 5 {
				if err := requestTLS(t, server.URL, client); err != nil {
					t.Errorf("TLS during renewal: %v", err)
				}
			}
		})
	}
	workers.Wait()
	current, err := runtime.TLSConfig().GetConfigForClient(nil)
	if err != nil {
		t.Fatal(err)
	}
	if current == previous || !current.Certificates[0].Leaf.NotAfter.Equal(fixture.now.Add(2*time.Hour)) {
		t.Fatal("renewal did not publish a new immutable snapshot")
	}
	if !previous.Certificates[0].Leaf.NotAfter.Equal(fixture.now.Add(time.Hour)) {
		t.Fatal("renewal mutated previous TLS snapshot")
	}
	if _, err := x509.ParseCertificate(current.Certificates[0].Certificate[0]); err != nil {
		t.Fatal(err)
	}
	if response := bootstrapRequest(runtime, http.MethodPut, installationJSON(t, cert)); response.Code != http.StatusBadRequest {
		t.Fatal("public HTTP replay rolled back the renewed certificate")
	}
	preserved, err := runtime.TLSConfig().GetConfigForClient(nil)
	if err != nil || preserved != current {
		t.Fatalf("replayed older certificate changed the current snapshot: %v", err)
	}
}
