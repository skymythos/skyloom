package sandboxdiagnostic

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/bootstrap/servergroup"
	protocol "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/identity"
)

func TestDiagnosticPreparedChildEnvironment(t *testing.T) {
	if os.Getenv("FUSION_DIAGNOSTIC_TEST_CHILD") != "1" {
		t.Skip("started by bootstrap credential boundary test")
	}
	if _, exists := os.LookupEnv(BootstrapKeyEnv); exists {
		t.Fatal("child inherited diagnostic bootstrap credential")
	}
}

func TestDiagnosticPrepareConsumesCredentialBeforeExternalTool(t *testing.T) {
	_, env, identity := diagnosticEnvironment(t)
	for key, value := range env {
		t.Setenv(key, value)
	}
	runtime, err := PrepareEnvironment(identity)
	if err != nil || runtime == nil {
		t.Fatalf("prepare identity err=%v", err)
	}
	if _, exists := os.LookupEnv(BootstrapKeyEnv); exists {
		t.Fatal("bootstrap credential remains in process environment")
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.CommandContext(t.Context(), executable, "-test.run=^TestDiagnosticPreparedChildEnvironment$")
	child.Env = append(os.Environ(), "FUSION_DIAGNOSTIC_TEST_CHILD=1")
	if output, err := child.CombinedOutput(); err != nil {
		t.Fatalf("external tool inherited bootstrap credential: %v %s", err, output)
	}
	mux := http.NewServeMux()
	executor := protocol.ExecutorFunc(func(context.Context, protocol.Request) (protocol.Report, error) { return protocol.Report{}, nil })
	if _, err := Attach(runtime, executor, func(context.Context, protocol.Request) error { return nil }, mux); err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, httptest.NewRequest(http.MethodGet, sandboxidentity.BootstrapPath, nil))
	if response.Code != http.StatusOK || !bytes.Contains(response.Body.Bytes(), []byte("csrPEM")) {
		t.Fatal("prepared identity lost CSR bootstrap after credential cleanup")
	}
}

func TestDiagnosticConfigurationRequiresCompleteFixedIdentity(t *testing.T) {
	authority, env, identity := diagnosticEnvironment(t)
	_ = authority
	for _, name := range []string{"legacy", "missing root", "empty key", "invalid key", "bad root", "wrong identity", "unknown identity field"} {
		t.Run(name, func(t *testing.T) {
			values := maps.Clone(env)
			switch name {
			case "legacy":
				clear(values)
			case "missing root":
				delete(values, RootPEMEnv)
			case "empty key":
				values[BootstrapKeyEnv] = ""
			case "invalid key":
				values[BootstrapKeyEnv] = "not-hex"
			case "bad root":
				values[RootPEMEnv] = "untrusted"
			case "wrong identity":
				values[IdentityEnv] = `{"Kind":"task","ID":"other","Generation":7}`
			case "unknown identity field":
				values[IdentityEnv] = `{"Kind":"task","ID":"task-1","Generation":7,"Root":"attacker"}`
			}
			server, err := Configure(mapLookup(values), identity, diagnosticTestExecutor(), func(context.Context, protocol.Request) error { return nil }, http.NewServeMux())
			if name == "legacy" {
				if server != nil || err != nil {
					t.Fatalf("legacy deployment not preserved: server=%v err=%v", server, err)
				}
			} else if err == nil || server != nil {
				t.Fatalf("invalid identity injection accepted: server=%v err=%v", server, err)
			}
		})
	}
}

func TestDiagnosticBootstrapAndMTLSListenerReachExecutor(t *testing.T) {
	authority, env, identity := diagnosticEnvironment(t)
	management := http.NewServeMux()
	var calls atomic.Int32
	executor := protocol.ExecutorFunc(func(_ context.Context, request protocol.Request) (protocol.Report, error) {
		calls.Add(1)
		return protocol.Report{DelegationID: request.DelegationID, ContextID: request.ContextID, Target: request.Target, Status: "completed", Text: "verified diagnostic"}, nil
	})
	server, err := Configure(mapLookup(env), identity, executor, func(context.Context, protocol.Request) error { return nil }, management)
	if err != nil {
		t.Fatal(err)
	}
	plain := httptest.NewRecorder()
	server.Handler.ServeHTTP(plain, httptest.NewRequest(http.MethodPost, A2APath, nil))
	if plain.Code != http.StatusForbidden || calls.Load() != 0 {
		t.Fatal("plaintext request reached diagnostic executor")
	}
	address, stop := startDiagnosticServerGroup(t, server)
	defer stop()
	client := diagnosticTLSClient(t, authority, identity)
	defer client.CloseIdleConnections()
	if response, err := client.Get("https://" + address + A2APath); err == nil {
		_ = response.Body.Close()
		t.Fatal("TLS accepted before certificate installation")
	}
	installDiagnosticCertificate(t, management, authority, env, identity)
	request := protocol.Request{DelegationID: "diagnostic-1", ContextID: "context-1", UserID: "user-1", Question: "inspect",
		Target: protocol.Target{Kind: identity.Kind, ID: identity.ID, WorkspaceID: "workspace-1", Generation: identity.Generation}}
	report, err := (&protocol.Client{HTTP: client}).Diagnose(t.Context(), "https://"+address+A2APath, request)
	if err != nil || report.Text != "verified diagnostic" || calls.Load() != 1 {
		t.Fatalf("mTLS did not reach executor: report=%+v calls=%d err=%v", report, calls.Load(), err)
	}
	noCertificate := client.Transport.(*http.Transport).TLSClientConfig.Clone()
	noCertificate.Certificates = nil
	unauthenticated := &http.Client{Transport: &http.Transport{TLSClientConfig: noCertificate}, Timeout: time.Second}
	defer unauthenticated.CloseIdleConnections()
	if response, err := unauthenticated.Get("https://" + address + A2APath); err == nil {
		_ = response.Body.Close()
		t.Fatal("diagnostic accepted TLS without client certificate")
	}
	if calls.Load() != 1 {
		t.Fatal("unauthenticated request reached executor")
	}
}

func diagnosticEnvironment(t *testing.T) (*sandboxidentity.Authority, map[string]string, sandboxidentity.Identity) {
	t.Helper()
	authority, err := sandboxidentity.NewAuthority(time.Now().Add(-time.Minute), 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	root, _ := authority.PEM()
	identity := sandboxidentity.Identity{Kind: "task", ID: "task-1", Generation: 7}
	raw, err := json.Marshal(identity)
	if err != nil {
		t.Fatal(err)
	}
	return authority, map[string]string{RootPEMEnv: string(root), BootstrapKeyEnv: hex.EncodeToString(bytes.Repeat([]byte{9}, 32)), IdentityEnv: string(raw)}, identity
}

func diagnosticTestExecutor() protocol.Executor {
	return protocol.ExecutorFunc(func(context.Context, protocol.Request) (protocol.Report, error) { return protocol.Report{}, nil })
}

func mapLookup(values map[string]string) func(string) (string, bool) {
	return func(key string) (string, bool) { value, ok := values[key]; return value, ok }
}

func installDiagnosticCertificate(t *testing.T, management http.Handler, authority *sandboxidentity.Authority, env map[string]string, identity sandboxidentity.Identity) {
	t.Helper()
	response := httptest.NewRecorder()
	management.ServeHTTP(response, httptest.NewRequest(http.MethodGet, sandboxidentity.BootstrapPath, nil))
	var csr struct{ CSRPEM, Proof string }
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &csr) != nil {
		t.Fatal("CSR bootstrap unavailable")
	}
	key, err := hex.DecodeString(env[BootstrapKeyEnv])
	if err != nil {
		t.Fatal(err)
	}
	if !sandboxidentity.VerifyCSRProof(key, identity, []byte(csr.CSRPEM), csr.Proof) {
		t.Fatal("CSR proof does not match fixed injected identity")
	}
	certificate, err := authority.IssueCSR([]byte(csr.CSRPEM), identity, []net.IP{net.ParseIP("127.0.0.1")}, time.Hour, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(map[string]string{"certificatePEM": string(certificate)})
	if err != nil {
		t.Fatal(err)
	}
	response = httptest.NewRecorder()
	management.ServeHTTP(response, httptest.NewRequest(http.MethodPut, sandboxidentity.BootstrapPath, bytes.NewReader(body)))
	if response.Code != http.StatusNoContent {
		t.Fatalf("certificate installation failed: %s", response.Body.String())
	}
}

func diagnosticTLSClient(t *testing.T, authority *sandboxidentity.Authority, expected sandboxidentity.Identity) *http.Client {
	t.Helper()
	csr, key, err := sandboxidentity.NewCSR()
	if err != nil {
		t.Fatal(err)
	}
	certificate, err := authority.IssueCSR(csr, sandboxidentity.Identity{Kind: "control-plane", ID: "cp-1", Generation: 1}, nil, time.Hour, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	root, _ := authority.PEM()
	config, err := sandboxidentity.ClientTLS(root, certificate, key, expected)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Transport: &http.Transport{TLSClientConfig: config, TLSHandshakeTimeout: time.Second}, Timeout: 3 * time.Second}
}

func startDiagnosticServerGroup(t *testing.T, server *http.Server) (string, func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	address := make(chan string, 1)
	server.Addr, server.ErrorLog = "127.0.0.1:0", log.New(io.Discard, "", 0)
	server.BaseContext = func(listener net.Listener) context.Context { address <- listener.Addr().String(); return ctx }
	done := make(chan error, 1)
	go func() { done <- servergroup.Run(ctx, nil, server) }()
	select {
	case value := <-address:
		return value, func() {
			cancel()
			select {
			case err := <-done:
				if err != nil {
					t.Error(err)
				}
			case <-time.After(5 * time.Second):
				t.Error("TLS server group did not stop")
			}
		}
	case <-time.After(5 * time.Second):
		cancel()
		t.Fatal("TLS listener did not start")
		return "", func() {}
	}
}
