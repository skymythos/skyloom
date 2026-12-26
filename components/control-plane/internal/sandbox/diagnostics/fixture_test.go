package diagnostics

import (
	"context"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/identity"
)

type bootstrapFixture struct {
	service    *Service
	identity   sandboxidentity.Identity
	management *httptest.Server
	tlsServer  *httptest.Server
	current    atomic.Pointer[tls.Config]
	tamper     atomic.Bool
	installs   atomic.Int32
}

func newFixture(t *testing.T, executor sandboxdiagnostic.Executor) *bootstrapFixture {
	t.Helper()
	service, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	identity := sandboxidentity.Identity{Kind: "development", ID: "sandbox-1", Generation: 7}
	root, key, err := service.Provision(identity)
	if err != nil {
		t.Fatal(err)
	}
	csr, private, err := sandboxidentity.NewCSR()
	if err != nil {
		t.Fatal(err)
	}
	fixture := &bootstrapFixture{service: service, identity: identity}
	fixture.management = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != sandboxidentity.BootstrapPath {
			http.NotFound(w, r)
			return
		}
		switch r.Method {
		case http.MethodGet:
			proof, proofErr := sandboxidentity.CSRProof(key, identity, csr)
			if proofErr != nil {
				t.Error(proofErr)
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			if fixture.tamper.Load() {
				proof = strings.Repeat("0", 64)
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"csrPEM": string(csr), "proof": proof})
		case http.MethodPut:
			fixture.install(t, w, r, root, private, key)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	fixture.tlsServer = httptest.NewUnstartedServer(sandboxdiagnostic.NewHandler(executor, func(ctx context.Context, request sandboxdiagnostic.Request) error {
		if request.Target.ID != identity.ID {
			return errors.New("target mismatch")
		}
		return nil
	}))
	fixture.tlsServer.TLS = &tls.Config{MinVersion: tls.VersionTLS13, GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) {
		config := fixture.current.Load()
		if config == nil {
			return nil, errors.New("certificate not installed")
		}
		return config, nil
	}}
	fixture.tlsServer.StartTLS()
	t.Cleanup(fixture.management.Close)
	t.Cleanup(fixture.tlsServer.Close)
	return fixture
}

func (f *bootstrapFixture) install(t *testing.T, w http.ResponseWriter, r *http.Request, root, private, key []byte) {
	t.Helper()
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		t.Error(err)
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if strings.Contains(string(raw), string(key)) || strings.Contains(string(raw), hex.EncodeToString(key)) ||
		strings.Contains(string(raw), "PRIVATE KEY") || strings.Contains(string(raw), "model-secret") {
		t.Error("bootstrap transmitted secret material")
	}
	var payload struct {
		CertificatePEM string `json:"certificatePEM"`
	}
	if json.Unmarshal(raw, &payload) != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	config, err := sandboxidentity.ServerTLS(root, []byte(payload.CertificatePEM), private)
	if err != nil {
		t.Error(err)
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	identity, err := sandboxidentity.CertificateIdentity(config.Certificates[0].Leaf)
	if err != nil || identity != f.identity {
		t.Errorf("certificate identity=%+v err=%v", identity, err)
	}
	if err := config.Certificates[0].Leaf.VerifyHostname("127.0.0.1"); err != nil {
		t.Error(err)
	}
	f.current.Store(config)
	f.installs.Add(1)
	w.WriteHeader(http.StatusNoContent)
}

func fixtureRequest() sandboxdiagnostic.Request {
	return sandboxdiagnostic.Request{DelegationID: "delegation-1", ContextID: "context-1", UserID: "user-1", Question: "检查目录",
		Target: sandboxdiagnostic.Target{Kind: "development", ID: "sandbox-1", WorkspaceID: "workspace-1", Generation: 7},
		Model:  &sandboxdiagnostic.Model{APIKey: "model-secret"}}
}

func (f *bootstrapFixture) bootstrap(t *testing.T) {
	t.Helper()
	endpoint, _ := url.Parse(f.management.URL + sandboxidentity.BootstrapPath)
	if err := f.service.bootstrap(t.Context(), endpoint, net.ParseIP("127.0.0.1"), f.identity, ""); err != nil {
		t.Fatal(err)
	}
}
