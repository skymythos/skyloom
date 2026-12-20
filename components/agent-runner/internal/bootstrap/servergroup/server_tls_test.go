package servergroup

import (
	"context"
	"crypto/tls"
	"io"
	"log"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/identity"
)

func TestDiagnosticMTLSListenerServesAndShutsDownWithGroup(t *testing.T) {
	authority, err := sandboxidentity.NewAuthority(time.Now().Add(-time.Minute), 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	root, _ := authority.PEM()
	identity := sandboxidentity.Identity{Kind: "task", ID: "task", Generation: 7}
	serverCSR, serverKey, err := sandboxidentity.NewCSR()
	if err != nil {
		t.Fatal(err)
	}
	serverCert, err := authority.IssueCSR(serverCSR, identity, []net.IP{net.ParseIP("127.0.0.1")}, time.Hour, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	serverTLS, err := sandboxidentity.ServerTLS(root, serverCert, serverKey)
	if err != nil {
		t.Fatal(err)
	}
	clientCSR, clientKey, err := sandboxidentity.NewCSR()
	if err != nil {
		t.Fatal(err)
	}
	clientCert, err := authority.IssueCSR(clientCSR, sandboxidentity.Identity{Kind: "control-plane", ID: "cp", Generation: 1}, nil, time.Hour, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	clientTLS, err := sandboxidentity.ClientTLS(root, clientCert, clientKey, identity)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	addresses, done := make(chan string, 1), make(chan error, 1)
	var calls atomic.Int32
	server := &http.Server{Addr: "127.0.0.1:0", TLSConfig: serverTLS, ErrorLog: log.New(io.Discard, "", 0), BaseContext: func(listener net.Listener) context.Context { addresses <- listener.Addr().String(); return ctx }, Handler: http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.TLS == nil || len(request.TLS.VerifiedChains) == 0 {
			http.Error(w, "unverified", http.StatusForbidden)
			return
		}
		calls.Add(1)
		w.WriteHeader(http.StatusNoContent)
	})}
	go func() { done <- Run(ctx, nil, server) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
			t.Error("TLS server group did not stop")
		}
	})
	var address string
	select {
	case address = <-addresses:
	case <-time.After(5 * time.Second):
		t.Fatal("TLS listener did not start")
	}
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: clientTLS}, Timeout: time.Second}
	defer client.CloseIdleConnections()
	response, err := client.Get("https://" + address)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusNoContent || calls.Load() != 1 {
		t.Fatal("verified client did not reach TLS handler")
	}
	withoutCertificate := clientTLS.Clone()
	withoutCertificate.Certificates = []tls.Certificate{}
	anonymous := &http.Client{Transport: &http.Transport{TLSClientConfig: withoutCertificate}, Timeout: time.Second}
	defer anonymous.CloseIdleConnections()
	if response, err := anonymous.Get("https://" + address); err == nil {
		_ = response.Body.Close()
		t.Fatal("TLS listener accepted missing client identity")
	}
	if calls.Load() != 1 {
		t.Fatal("unverified client reached handler")
	}
}
