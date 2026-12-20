package kuberest

import (
	"net"
	"testing"
)

func FuzzValidDNSLabelAndFirstRoutableIP(f *testing.F) {
	f.Add("valid-label-1", "10.0.0.5", "127.0.0.1")
	f.Add("-invalid", "::1", "169.254.1.1")
	f.Add("a", " 192.168.1.20 ", "")
	f.Fuzz(func(t *testing.T, label, ipA, ipB string) {
		if ValidDNSLabel(label) && (len(label) == 0 || len(label) > 63) {
			t.Fatalf("accepted invalid DNS label length: %q", label)
		}
		resolved := FirstRoutableIP([]string{ipA, ipB})
		if resolved == "" {
			return
		}
		parsed := net.ParseIP(resolved)
		if parsed == nil || parsed.IsLoopback() || parsed.IsLinkLocalUnicast() || !parsed.IsGlobalUnicast() {
			t.Fatalf("returned non-routable IP %q", resolved)
		}
	})
}
