package sandboxidentity

import (
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

type tlsFixture struct {
	authority               *Authority
	now                     time.Time
	identity                Identity
	root, server, serverKey []byte
	client, clientKey       []byte
}

func newTLSFixture(t *testing.T) tlsFixture {
	t.Helper()
	authority, now := testAuthority(t)
	root, _ := authority.PEM()
	identity := Identity{Kind: "task", ID: "job-1", Generation: 2}
	server, serverKey := testCertificate(t, authority, identity, []net.IP{net.ParseIP("127.0.0.1")}, 6*time.Hour, now)
	client, clientKey := testCertificate(t, authority, Identity{Kind: "control-plane", ID: "cp", Generation: 1}, nil, time.Hour, now)
	return tlsFixture{authority: authority, now: now, identity: identity, root: root, server: server, serverKey: serverKey, client: client, clientKey: clientKey}
}

func (f tlsFixture) configs(t *testing.T) (*tls.Config, *tls.Config) {
	t.Helper()
	server, err := ServerTLS(f.root, f.server, f.serverKey)
	if err != nil {
		t.Fatal(err)
	}
	client, err := ClientTLS(f.root, f.client, f.clientKey, f.identity)
	if err != nil {
		t.Fatal(err)
	}
	return server, client
}

func startTLSServer(t *testing.T, config *tls.Config) *httptest.Server {
	t.Helper()
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.TLS = config
	server.StartTLS()
	t.Cleanup(server.Close)
	return server
}

func requestTLS(t *testing.T, address string, config *tls.Config) error {
	t.Helper()
	transport := &http.Transport{TLSClientConfig: config, DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 3 * time.Second}
	response, err := client.Get(address)
	if err != nil {
		return err
	}
	if err := response.Body.Close(); err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("unexpected HTTP status %d", response.StatusCode)
	}
	if response.TLS == nil || response.TLS.Version != tls.VersionTLS13 {
		t.Fatal("connection did not negotiate TLS 1.3")
	}
	return nil
}

func TestMutualTLSHandshake(t *testing.T) {
	fixture := newTLSFixture(t)
	server, client := fixture.configs(t)
	if server.MinVersion != tls.VersionTLS13 || client.MinVersion != tls.VersionTLS13 || server.ClientAuth != tls.RequireAndVerifyClientCert {
		t.Fatal("TLS configuration does not require TLS 1.3 mTLS")
	}
	if err := requestTLS(t, startTLSServer(t, server).URL, client); err != nil {
		t.Fatal(err)
	}
}

func TestMutualTLSRejectsUntrustedAndWrongIdentity(t *testing.T) {
	fixture := newTLSFixture(t)
	other, _ := testAuthority(t)
	otherRoot, _ := other.PEM()
	cases := []struct {
		name      string
		configure func(t *testing.T, server, client *tls.Config)
	}{
		{"wrong server CA", func(t *testing.T, _ *tls.Config, client *tls.Config) {
			pool := x509.NewCertPool()
			if !pool.AppendCertsFromPEM(otherRoot) {
				t.Fatal("cannot load alternate root")
			}
			client.RootCAs = pool
		}},
		{"wrong client CA", func(t *testing.T, server, _ *tls.Config) {
			pool := x509.NewCertPool()
			if !pool.AppendCertsFromPEM(otherRoot) {
				t.Fatal("cannot load alternate root")
			}
			server.ClientCAs = pool
		}},
		{"wrong IP", func(_ *testing.T, _ *tls.Config, client *tls.Config) {
			client.ServerName = "127.0.0.2"
		}},
		{"wrong workload ID", func(t *testing.T, _ *tls.Config, client *tls.Config) {
			expected := fixture.identity
			expected.ID = "job-2"
			other, err := ClientTLS(fixture.root, fixture.client, fixture.clientKey, expected)
			if err != nil {
				t.Fatal(err)
			}
			client.VerifyConnection = other.VerifyConnection
		}},
		{"wrong generation", func(t *testing.T, _ *tls.Config, client *tls.Config) {
			expected := fixture.identity
			expected.Generation++
			other, err := ClientTLS(fixture.root, fixture.client, fixture.clientKey, expected)
			if err != nil {
				t.Fatal(err)
			}
			client.VerifyConnection = other.VerifyConnection
		}},
		{"missing client certificate", func(_ *testing.T, _ *tls.Config, client *tls.Config) {
			client.Certificates = nil
		}},
		{"expired server certificate", func(_ *testing.T, _ *tls.Config, client *tls.Config) {
			client.Time = func() time.Time { return fixture.now.Add(7 * time.Hour) }
		}},
		{"expired client certificate", func(_ *testing.T, server, _ *tls.Config) {
			server.Time = func() time.Time { return fixture.now.Add(2 * time.Hour) }
		}},
		{"TLS 1.2", func(_ *testing.T, _ *tls.Config, client *tls.Config) {
			client.MinVersion = tls.VersionTLS12
			client.MaxVersion = tls.VersionTLS12
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server, client := fixture.configs(t)
			tc.configure(t, server, client)
			if err := requestTLS(t, startTLSServer(t, server).URL, client); err == nil {
				t.Fatal("unexpected successful TLS request")
			}
		})
	}
}

// 重新签发仅用于模拟拥有 CA 签名但违反协议身份约束的对端，验证服务端不只检查 EKU。
func resignCertificate(t *testing.T, authority *Authority, pair tls.Certificate, modify func(*x509.Certificate)) tls.Certificate {
	t.Helper()
	leaf := *pair.Leaf
	modify(&leaf)
	der, err := x509.CreateCertificate(rand.Reader, &leaf, authority.certificate, leaf.PublicKey, authority.key)
	if err != nil {
		t.Fatal(err)
	}
	pair.Certificate = [][]byte{der}
	pair.Leaf, err = x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return pair
}

func TestServerRejectsWrongClientURIWithValidClientEKU(t *testing.T) {
	fixture := newTLSFixture(t)
	for _, name := range []string{"wrong kind", "missing URI", "multiple URI"} {
		t.Run(name, func(t *testing.T) {
			server, client := fixture.configs(t)
			client.Certificates[0] = resignCertificate(t, fixture.authority, client.Certificates[0], func(cert *x509.Certificate) {
				switch name {
				case "wrong kind":
					uri, err := fixture.identity.URI()
					if err != nil {
						t.Fatal(err)
					}
					cert.URIs[0] = uri
				case "missing URI":
					cert.URIs = nil
				case "multiple URI":
					cert.URIs = append(cert.URIs, cert.URIs[0])
				}
			})
			if err := requestTLS(t, startTLSServer(t, server).URL, client); err == nil {
				t.Fatal("accepted invalid control-plane identity")
			}
		})
	}
}

func TestTLSCertificateHotReload(t *testing.T) {
	fixture := newTLSFixture(t)
	serverConfig, clientConfig := fixture.configs(t)
	var current atomic.Pointer[tls.Certificate]
	current.Store(&serverConfig.Certificates[0])
	// httptest 会为无静态证书的顶层配置注入测试证书，改由握手回调返回真实动态配置。
	dynamicConfig := serverConfig.Clone()
	dynamicConfig.Certificates = nil
	dynamicConfig.GetCertificate = func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
		return current.Load(), nil
	}
	serverConfig.GetConfigForClient = func(*tls.ClientHelloInfo) (*tls.Config, error) {
		return dynamicConfig, nil
	}
	clientCertificate := clientConfig.Certificates[0]
	clientConfig.Certificates = nil
	clientConfig.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
		return &clientCertificate, nil
	}
	server := startTLSServer(t, serverConfig)
	if err := requestTLS(t, server.URL, clientConfig); err != nil {
		t.Fatal(err)
	}
	cert, key := testCertificate(t, fixture.authority, fixture.identity, []net.IP{net.ParseIP("127.0.0.1")}, time.Hour, fixture.now)
	renewed, err := tls.X509KeyPair(cert, key)
	if err != nil {
		t.Fatal(err)
	}
	current.Store(&renewed)
	if err := requestTLS(t, server.URL, clientConfig); err != nil {
		t.Fatalf("renewed certificate handshake failed: %v", err)
	}
	wrong := fixture.identity
	wrong.Generation++
	uri, err := wrong.URI()
	if err != nil {
		t.Fatal(err)
	}
	wrongPair := resignCertificate(t, fixture.authority, renewed, func(cert *x509.Certificate) { cert.URIs[0] = uri })
	current.Store(&wrongPair)
	if err := requestTLS(t, server.URL, clientConfig); err == nil {
		t.Fatal("certificate reload bypassed expected generation")
	}
}

func TestTLSConstructorsRejectInvalidIdentity(t *testing.T) {
	fixture := newTLSFixture(t)
	if _, err := ServerTLS(fixture.root, fixture.client, fixture.clientKey); err == nil {
		t.Error("accepted control-plane server")
	}
	if _, err := ClientTLS(fixture.root, fixture.server, fixture.serverKey, fixture.identity); err == nil {
		t.Error("accepted task client")
	}
	if _, err := ClientTLS(fixture.root, fixture.client, fixture.clientKey, Identity{Kind: "control-plane", ID: "cp", Generation: 1}); err == nil {
		t.Error("accepted expected control-plane server")
	}
	if _, err := ClientTLS(fixture.root, fixture.client, fixture.clientKey, Identity{}); err == nil {
		t.Error("accepted invalid expected identity")
	}
	if _, err := ServerTLS(nil, fixture.server, fixture.serverKey); err == nil {
		t.Error("accepted invalid CA")
	}
	if _, err := ServerTLS(fixture.root, fixture.server, fixture.clientKey); err == nil {
		t.Error("accepted mismatched key")
	}
}
