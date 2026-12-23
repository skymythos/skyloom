package sandboxidentity

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"net"
	"net/url"
	"testing"
	"time"
)

func testAuthority(t *testing.T) (*Authority, time.Time) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	authority, err := NewAuthority(now.Add(-4*time.Hour), 72*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return authority, now
}

func testCertificate(t *testing.T, authority *Authority, identity Identity, ips []net.IP, ttl time.Duration, now time.Time) ([]byte, []byte) {
	t.Helper()
	csr, key, err := NewCSR()
	if err != nil {
		t.Fatal(err)
	}
	cert, err := authority.IssueCSR(csr, identity, ips, ttl, now)
	if err != nil {
		t.Fatal(err)
	}
	return cert, key
}

func TestAuthorityPEMRoundTripAndIsolation(t *testing.T) {
	authority, now := testAuthority(t)
	certPEM, keyPEM := authority.PEM()
	loaded, err := ParseAuthority(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	certPEM[0], keyPEM[0] = 0, 0
	cert, key := loaded.PEM()
	if cert[0] != '-' || key[0] != '-' {
		t.Fatal("ParseAuthority retained caller-owned buffers")
	}
	certPEM, keyPEM = authority.PEM()
	if certPEM[0] != '-' || keyPEM[0] != '-' {
		t.Fatal("PEM exposed authority-owned buffers")
	}
	csr, _, err := NewCSR()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := loaded.IssueCSR(csr, Identity{Kind: "control-plane", ID: "cp", Generation: 1}, nil, time.Hour, now); err != nil {
		t.Fatal(err)
	}
}

func TestAuthorityRejectsInvalidMaterial(t *testing.T) {
	authority, now := testAuthority(t)
	other, _ := testAuthority(t)
	cert, key := authority.PEM()
	_, wrongKey := other.PEM()
	leaf, leafKey := testCertificate(t, authority, Identity{Kind: "control-plane", ID: "cp", Generation: 1}, nil, time.Hour, now)
	for _, tc := range []struct{ cert, key []byte }{
		{nil, key}, {cert, nil}, {cert, wrongKey}, {leaf, leafKey},
		{append(append([]byte{}, cert...), cert...), key},
		{append([]byte("garbage\n"), cert...), key},
		{cert, append(append([]byte{}, key...), key...)},
	} {
		if _, err := ParseAuthority(tc.cert, tc.key); err == nil {
			t.Error("accepted invalid CA material")
		}
	}
	if _, err := NewAuthority(now, 0); err == nil {
		t.Fatal("accepted zero CA lifetime")
	}
}

func TestIssueCSRControlsIdentityAndUsage(t *testing.T) {
	authority, now := testAuthority(t)
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	forgedURI, err := url.Parse("spiffe://attacker/root")
	if err != nil {
		t.Fatal(err)
	}
	csrDER, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{
		Subject: pkix.Name{CommonName: "attacker"}, DNSNames: []string{"attacker.test"},
		IPAddresses: []net.IP{net.ParseIP("192.0.2.99")}, URIs: []*url.URL{forgedURI},
		ExtraExtensions: []pkix.Extension{{Id: []int{2, 5, 29, 19}, Critical: true, Value: []byte{0x30, 0x03, 0x01, 0x01, 0xff}}},
	}, key)
	if err != nil {
		t.Fatal(err)
	}
	csr := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csrDER})
	for _, kind := range []string{"control-plane", "development", "task", "automation"} {
		identity := Identity{Kind: kind, ID: "trusted", Generation: 3}
		certPEM, err := authority.IssueCSR(csr, identity, []net.IP{net.ParseIP("127.0.0.1")}, time.Hour, now)
		if err != nil {
			t.Fatal(err)
		}
		block, _ := pem.Decode(certPEM)
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			t.Fatal(err)
		}
		got, err := CertificateIdentity(cert)
		if err != nil || got != identity || cert.IsCA || cert.Subject.CommonName != "" || len(cert.DNSNames) != 0 {
			t.Fatalf("CSR overrode trusted identity: %+v, %v", cert, err)
		}
		if len(cert.IPAddresses) != 1 || !cert.IPAddresses[0].Equal(net.ParseIP("127.0.0.1")) {
			t.Fatalf("CSR overrode trusted IP: %v", cert.IPAddresses)
		}
		wantUsage := x509.ExtKeyUsageServerAuth
		if kind == "control-plane" {
			wantUsage = x509.ExtKeyUsageClientAuth
		}
		if len(cert.ExtKeyUsage) != 1 || cert.ExtKeyUsage[0] != wantUsage {
			t.Fatalf("wrong usage: %v", cert.ExtKeyUsage)
		}
		if !cert.NotBefore.Equal(now) || !cert.NotAfter.Equal(now.Add(time.Hour)) {
			t.Fatalf("wrong validity: %v - %v", cert.NotBefore, cert.NotAfter)
		}
		if err := cert.CheckSignatureFrom(authority.certificate); err != nil {
			t.Fatal(err)
		}
	}
}

func TestIssueCSRRejectsInvalidSignature(t *testing.T) {
	authority, now := testAuthority(t)
	csr, _, err := NewCSR()
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(csr)
	block.Bytes[len(block.Bytes)-1] ^= 1
	corrupted := pem.EncodeToMemory(block)
	if _, err := authority.IssueCSR(corrupted, Identity{Kind: "control-plane", ID: "cp", Generation: 1}, nil, time.Hour, now); err == nil {
		t.Fatal("issued certificate for invalid CSR signature")
	}
}

func TestIssueCSRRejectsInvalidLifetimeAndIPs(t *testing.T) {
	authority, now := testAuthority(t)
	csr, _, err := NewCSR()
	if err != nil {
		t.Fatal(err)
	}
	identity := Identity{Kind: "task", ID: "job", Generation: 1}
	for _, tc := range []struct {
		ttl time.Duration
		now time.Time
		ips []net.IP
	}{
		{0, now, []net.IP{net.ParseIP("127.0.0.1")}},
		{MaxCertificateLifetime + time.Second, now, []net.IP{net.ParseIP("127.0.0.1")}},
		{time.Hour, authority.certificate.NotBefore.Add(-time.Second), []net.IP{net.ParseIP("127.0.0.1")}},
		{time.Hour, authority.certificate.NotAfter, []net.IP{net.ParseIP("127.0.0.1")}},
		{time.Hour, authority.certificate.NotAfter.Add(-time.Minute), []net.IP{net.ParseIP("127.0.0.1")}},
		{time.Hour, now, nil}, {time.Hour, now, []net.IP{nil}},
		{time.Hour, now, []net.IP{net.IPv4zero}},
		{time.Hour, now, []net.IP{net.ParseIP("224.0.0.1")}},
	} {
		if _, err := authority.IssueCSR(csr, identity, tc.ips, tc.ttl, tc.now); err == nil {
			t.Errorf("accepted invalid issuance %+v", tc)
		}
	}
	var missing *Authority
	if _, err := missing.IssueCSR(csr, identity, nil, time.Hour, now); err == nil {
		t.Fatal("accepted uninitialized authority")
	}
	certPEM, key := testCertificate(t, authority, identity, []net.IP{net.ParseIP("::1")}, MaxCertificateLifetime, now)
	if _, err := tls.X509KeyPair(certPEM, key); err != nil {
		t.Fatal(err)
	}
}
