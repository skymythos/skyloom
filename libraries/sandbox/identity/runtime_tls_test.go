package sandboxidentity

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRuntimeRejectsTLSBeforeCertificateInstallation(t *testing.T) {
	fixture := newTLSFixture(t)
	runtime := newTestRuntime(t, fixture.identity, fixture.root)
	server := startTLSServer(t, runtime.TLSConfig())
	if err := requestTLS(t, server.URL, mustClientConfig(t, fixture)); err == nil {
		t.Fatal("runtime accepted TLS before certificate installation")
	}
	if runtime.TLSConfig().MinVersion != tls.VersionTLS13 {
		t.Fatal("runtime permits TLS below version 1.3")
	}
}

func TestRuntimeDiagnosticAuthorization(t *testing.T) {
	fixture := newTLSFixture(t)
	runtime := newTestRuntime(t, fixture.identity, fixture.root)
	cert := issueRuntimeCertificate(t, fixture.authority, runtime, fixture.identity, fixture.now, time.Hour)
	response := bootstrapRequest(runtime, http.MethodPut, installationJSON(t, cert))
	if response.Code != http.StatusNoContent {
		t.Fatal(response.Body.String())
	}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if !runtime.AuthorizeDiagnostic(request) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.TLS = runtime.TLSConfig()
	server.StartTLS()
	t.Cleanup(server.Close)
	if err := requestTLS(t, server.URL, mustClientConfig(t, fixture)); err != nil {
		t.Fatalf("verified control-plane request rejected: %v", err)
	}
	for _, request := range []*http.Request{
		nil,
		httptest.NewRequest(http.MethodGet, "/diagnostic", nil),
		{TLS: &tls.ConnectionState{}},
		{TLS: &tls.ConnectionState{PeerCertificates: []*x509.Certificate{{}}}},
		{TLS: &tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{{}}}}},
	} {
		if runtime.AuthorizeDiagnostic(request) {
			t.Fatal("authorized request without a verified client certificate")
		}
	}
	_, client := fixture.configs(t)
	cpCert := client.Certificates[0].Leaf
	if !runtime.AuthorizeDiagnostic(&http.Request{TLS: &tls.ConnectionState{
		PeerCertificates: []*x509.Certificate{cpCert}, VerifiedChains: [][]*x509.Certificate{{cpCert, fixture.authority.certificate}},
	}}) {
		t.Fatal("valid verified client chain rejected")
	}
	serverCert := fixture.configsServerCertificate(t)
	if runtime.AuthorizeDiagnostic(&http.Request{TLS: &tls.ConnectionState{
		PeerCertificates: []*x509.Certificate{serverCert}, VerifiedChains: [][]*x509.Certificate{{serverCert, fixture.authority.certificate}},
	}}) {
		t.Fatal("authorized non-control-plane workload")
	}
}

func (f tlsFixture) configsServerCertificate(t *testing.T) *x509.Certificate {
	t.Helper()
	server, _ := f.configs(t)
	return server.Certificates[0].Leaf
}

func TestRuntimeInstallationRejectsWrongEKUAndMissingIP(t *testing.T) {
	fixture := newTLSFixture(t)
	runtime := newTestRuntime(t, fixture.identity, fixture.root)
	cert := issueRuntimeCertificate(t, fixture.authority, runtime, fixture.identity, fixture.now, time.Hour)
	pair, err := tls.X509KeyPair(cert, runtime.keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		modify func(*x509.Certificate)
	}{
		{"wrong EKU", func(cert *x509.Certificate) { cert.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth} }},
		{"missing IP", func(cert *x509.Certificate) { cert.IPAddresses = nil }},
		{"unspecified IP", func(cert *x509.Certificate) { cert.IPAddresses = []net.IP{net.IPv4zero} }},
		{"CA certificate", func(cert *x509.Certificate) { cert.IsCA = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			modified := resignCertificate(t, fixture.authority, pair, tc.modify)
			response := bootstrapRequest(runtime, http.MethodPut, installationJSON(t, encodeCertificate(modified.Certificate[0])))
			if response.Code != http.StatusBadRequest {
				t.Fatalf("accepted invalid installed certificate: HTTP %d", response.Code)
			}
		})
	}
}

func TestRuntimeRejectsRootReplacementAndKeepsTrustedRoot(t *testing.T) {
	fixture := newTLSFixture(t)
	runtime := newTestRuntime(t, fixture.identity, fixture.root)
	initial := issueRuntimeCertificate(t, fixture.authority, runtime, fixture.identity, fixture.now, time.Hour)
	if response := bootstrapRequest(runtime, http.MethodPut, installationJSON(t, initial)); response.Code != http.StatusNoContent {
		t.Fatal(response.Body.String())
	}
	server := startTLSServer(t, runtime.TLSConfig())
	client := mustClientConfig(t, fixture)
	if err := requestTLS(t, server.URL, client); err != nil {
		t.Fatal(err)
	}
	otherAuthority, now := testAuthority(t)
	otherRoot, _ := otherAuthority.PEM()
	rogue := issueRuntimeCertificate(t, otherAuthority, runtime, fixture.identity, now, 2*time.Hour)
	payload := installationJSON(t, rogue)
	if response := bootstrapRequest(runtime, http.MethodPut, payload); response.Code != http.StatusBadRequest {
		t.Fatal("accepted certificate from attacker root")
	}
	var replacement map[string]string
	if err := json.Unmarshal([]byte(payload), &replacement); err != nil {
		t.Fatal(err)
	}
	replacement["rootPEM"] = string(otherRoot)
	body, err := json.Marshal(replacement)
	if err != nil {
		t.Fatal(err)
	}
	if response := bootstrapRequest(runtime, http.MethodPut, string(body)); response.Code != http.StatusBadRequest {
		t.Fatal("accepted root replacement over public HTTP")
	}
	if err := requestTLS(t, server.URL, client); err != nil {
		t.Fatalf("root replacement disrupted original trusted TLS: %v", err)
	}
}
