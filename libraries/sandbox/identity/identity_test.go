package sandboxidentity

import (
	"crypto/x509"
	"net/url"
	"testing"
)

func TestIdentityURI(t *testing.T) {
	for _, kind := range []string{"control-plane", "development", "task", "automation"} {
		want := Identity{Kind: kind, ID: "job/中文:1", Generation: 42}
		uri, err := want.URI()
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := url.Parse(uri.String())
		if err != nil {
			t.Fatal(err)
		}
		got, err := ParseIdentityURI(parsed)
		if err != nil || got != want {
			t.Fatalf("round trip got %+v, %v; want %+v", got, err, want)
		}
	}
	uri, err := (Identity{Kind: "task", ID: "job-1", Generation: 2}).URI()
	if err != nil || uri.String() != "spiffe://fusion.internal/workload/task/am9iLTE/2" {
		t.Fatalf("unstable URI: %v, %v", uri, err)
	}
}

func TestIdentityRejectsInvalidValues(t *testing.T) {
	for _, identity := range []Identity{
		{}, {Kind: "other", ID: "job", Generation: 1},
		{Kind: "task", Generation: 1}, {Kind: "task", ID: "job"},
		{Kind: "task", ID: "job name", Generation: 1},
		{Kind: "task", ID: "job\n", Generation: 1},
		{Kind: "task", ID: string([]byte{255}), Generation: 1},
	} {
		if _, err := identity.URI(); err == nil {
			t.Errorf("accepted invalid identity %+v", identity)
		}
	}
}

func TestIdentityRejectsNonCanonicalURI(t *testing.T) {
	for _, raw := range []string{
		"https://fusion.internal/workload/task/am9iLTE/2",
		"spiffe://other/workload/task/am9iLTE/2",
		"spiffe://user@fusion.internal/workload/task/am9iLTE/2",
		"spiffe://fusion.internal:443/workload/task/am9iLTE/2",
		"spiffe://fusion.internal/workload/task/am9iLTE/02",
		"spiffe://fusion.internal/workload/task/am9iLTE/0",
		"spiffe://fusion.internal/workload/task/am9iLTE=/2",
		"spiffe://fusion.internal/workload/task/am9iLTF/2",
		"spiffe://fusion.internal/workload/task/am9iLTE/2?",
		"spiffe://fusion.internal/workload/task/am9iLTE/2#extra",
		"spiffe://fusion.internal/workload/task/%61m9iLTE/2",
		"spiffe://fusion.internal/workload/task/am9iLTE/2/",
		"spiffe://fusion.internal/workload/task/!/2",
		"spiffe://fusion.internal/workload/task/am9iLTE/18446744073709551616",
	} {
		t.Run(raw, func(t *testing.T) {
			uri, err := url.Parse(raw)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := ParseIdentityURI(uri); err == nil {
				t.Fatalf("accepted noncanonical URI %q", raw)
			}
		})
	}
	if _, err := ParseIdentityURI(nil); err == nil {
		t.Fatal("accepted nil URI")
	}
}

func TestCertificateIdentityRequiresExactlyOneURI(t *testing.T) {
	identity := Identity{Kind: "task", ID: "job", Generation: 1}
	uri, err := identity.URI()
	if err != nil {
		t.Fatal(err)
	}
	for _, cert := range []*x509.Certificate{nil, {}, {URIs: []*url.URL{uri, uri}}} {
		if _, err := CertificateIdentity(cert); err == nil {
			t.Fatal("accepted missing or ambiguous identity")
		}
	}
	got, err := CertificateIdentity(&x509.Certificate{URIs: []*url.URL{uri}})
	if err != nil || got != identity {
		t.Fatalf("got %+v, %v", got, err)
	}
}
