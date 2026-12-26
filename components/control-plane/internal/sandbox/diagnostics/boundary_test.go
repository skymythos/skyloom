package diagnostics

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/identity"
)

func TestManagementAddressAndTargetValidation(t *testing.T) {
	identity := sandboxidentity.Identity{Kind: "development", ID: "sandbox-1", Generation: 7}
	for _, address := range []string{"https://127.0.0.1", "http://example.com", "http://u:p@127.0.0.1", "http://127.0.0.1?x=y",
		"http://127.0.0.1?", "http://127.0.0.1#fragment", "http://0.0.0.0", "http://224.1.1.1"} {
		_, _, err := validateEndpoint(Endpoint{ManagementURL: address, Identity: identity}, fixtureRequest().Target)
		if err == nil {
			t.Fatalf("accepted %s", address)
		}
	}
	request := fixtureRequest()
	request.Target.Generation++
	if _, _, err := validateEndpoint(Endpoint{ManagementURL: "http://127.0.0.1", Identity: identity}, request.Target); err == nil {
		t.Fatal("accepted mismatched target generation")
	}
	address, ip, err := validateEndpoint(Endpoint{ManagementURL: "http://[::1]:8080/ignored", Identity: identity}, fixtureRequest().Target)
	if err != nil || !ip.Equal(net.ParseIP("::1")) || address.Path != sandboxidentity.BootstrapPath {
		t.Fatalf("address=%v ip=%s err=%v", address, ip, err)
	}
}

func TestPublicDiagnoseFailsBeforeSendingCredentials(t *testing.T) {
	service, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	identity := sandboxidentity.Identity{Kind: "development", ID: "sandbox-1", Generation: 7}
	request := fixtureRequest()
	if _, err := service.Diagnose(t.Context(), Endpoint{ManagementURL: "http://example.com", Identity: identity}, request); err == nil {
		t.Fatal("domain address accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := service.Diagnose(ctx, Endpoint{ManagementURL: "http://127.0.0.1:1", Identity: identity}, request); err == nil {
		t.Fatal("canceled request accepted")
	}
}

func TestMalformedAndOversizedBootstrapResponses(t *testing.T) {
	for _, body := range []string{`{`, `{"csrPEM":"bad","proof":"zz"}`, strings.Repeat("x", maxBootstrapBytes+1)} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(body)) }))
		_, err := fetchCSR(t.Context(), server.Client(), server.URL, []byte("key"), sandboxidentity.Identity{Kind: "task", ID: "task-1", Generation: 1}, "")
		server.Close()
		if err == nil {
			t.Fatal("invalid CSR response accepted")
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusBadRequest) }))
	defer server.Close()
	if err := installCertificate(t.Context(), server.Client(), server.URL, []byte("public certificate"), ""); err == nil {
		t.Fatal("failed certificate installation reported success")
	}
	endpoint, _ := url.Parse(server.URL)
	if endpoint.Scheme != "http" {
		t.Fatal("fixture did not use plain bootstrap HTTP")
	}
}
