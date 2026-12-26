package diagnostics

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/identity"
)

func TestBootstrapAndMutualTLS(t *testing.T) {
	fixture := newFixture(t, sandboxdiagnostic.ExecutorFunc(func(context.Context, sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
		return sandboxdiagnostic.Report{Text: "diagnosed"}, nil
	}))
	fixture.bootstrap(t)
	report, err := fixture.service.invoke(t.Context(), fixture.tlsServer.URL, fixture.identity, fixtureRequest())
	if err != nil || report.Text != "diagnosed" {
		t.Fatalf("report=%+v err=%v", report, err)
	}
	certificate := fixture.current.Load().Certificates[0].Leaf
	if certificate.NotAfter.Sub(certificate.NotBefore) != certificateTTL {
		t.Fatal("incorrect certificate lifetime")
	}
	// 每次请求新签发服务端证书，固定本地私钥仍保持 CSR 与安装证书匹配。
	fixture.bootstrap(t)
	if certificate.SerialNumber.Cmp(fixture.current.Load().Certificates[0].Leaf.SerialNumber) == 0 {
		t.Fatal("certificate was not renewed")
	}
	if fixture.installs.Load() != 2 {
		t.Fatalf("installs=%d", fixture.installs.Load())
	}
}

func TestBootstrapProofFailureAndRedirect(t *testing.T) {
	fixture := newFixture(t, sandboxdiagnostic.ExecutorFunc(func(context.Context, sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
		return sandboxdiagnostic.Report{}, nil
	}))
	fixture.tamper.Store(true)
	endpoint, _ := url.Parse(fixture.management.URL + sandboxidentity.BootstrapPath)
	if err := fixture.service.bootstrap(t.Context(), endpoint, net.ParseIP("127.0.0.1"), fixture.identity, ""); err == nil {
		t.Fatal("forged CSR proof accepted")
	}
	if fixture.installs.Load() != 0 {
		t.Fatal("installed certificate after failed proof")
	}
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, fixture.management.URL, http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()
	endpoint, _ = url.Parse(redirect.URL)
	if err := fixture.service.bootstrap(t.Context(), endpoint, net.ParseIP("127.0.0.1"), fixture.identity, ""); err == nil {
		t.Fatal("bootstrap followed redirect")
	}
}

func TestProvisionIsPersistentAndGenerationBound(t *testing.T) {
	directory := t.TempDir()
	first, err := New(directory)
	if err != nil {
		t.Fatal(err)
	}
	identity := sandboxidentity.Identity{Kind: "task", ID: "task-1", Generation: 1}
	root, key, err := first.Provision(identity)
	if err != nil || len(key) != 32 {
		t.Fatalf("key length=%d err=%v", len(key), err)
	}
	second, err := New(directory)
	if err != nil {
		t.Fatal(err)
	}
	reloadedRoot, reloadedKey, err := second.Provision(identity)
	if err != nil || !bytes.Equal(root, reloadedRoot) || !bytes.Equal(key, reloadedKey) {
		t.Fatal("CA or bootstrap key changed on reload")
	}
	identity.Generation++
	_, different, err := second.Provision(identity)
	if err != nil || bytes.Equal(key, different) {
		t.Fatal("bootstrap key is not bound to generation")
	}
	identity.Kind = "control-plane"
	if _, _, err := second.Provision(identity); err == nil {
		t.Fatal("control-plane bootstrap material exposed")
	}
}

func TestTargetIPAndIdentityAreVerified(t *testing.T) {
	fixture := newFixture(t, sandboxdiagnostic.ExecutorFunc(func(context.Context, sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
		return sandboxdiagnostic.Report{}, nil
	}))
	fixture.bootstrap(t)
	wrong := fixture.identity
	wrong.Generation++
	if _, err := fixture.service.invoke(t.Context(), fixture.tlsServer.URL, wrong, fixtureRequest()); err == nil {
		t.Fatal("stale workload certificate accepted")
	}
	config, err := fixture.service.clientTLS(fixture.identity)
	if err != nil {
		t.Fatal(err)
	}
	config.ServerName = "127.0.0.2"
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: config}}
	expectHandshakeFailure(t, client, fixture.tlsServer.URL)
	client = &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: config.RootCAs}}}
	expectHandshakeFailure(t, client, fixture.tlsServer.URL)
}

func expectHandshakeFailure(t *testing.T, client *http.Client, endpoint string) {
	t.Helper()
	response, err := client.Get(endpoint)
	if response != nil {
		_ = response.Body.Close()
	}
	client.CloseIdleConnections()
	if err == nil {
		t.Fatal("TLS handshake unexpectedly succeeded")
	}
}

func TestRequestCancellationReachesDiagnosticRuntime(t *testing.T) {
	started, stopped := make(chan struct{}), make(chan struct{})
	fixture := newFixture(t, sandboxdiagnostic.ExecutorFunc(func(ctx context.Context, _ sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
		close(started)
		<-ctx.Done()
		close(stopped)
		return sandboxdiagnostic.Report{}, ctx.Err()
	}))
	fixture.bootstrap(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := fixture.service.invoke(ctx, fixture.tlsServer.URL, fixture.identity, fixtureRequest())
		result <- err
	}()
	<-started
	cancel()
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("runtime did not observe cancellation")
	}
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation error=%v", err)
	}
}
