package mcpendpoint

import (
	"errors"
	"net/netip"
	"strings"
	"testing"
)

func lookup(values map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) { value, ok := values[name]; return value, ok }
}

func TestFromEnvDefaultsToPlaintext(t *testing.T) {
	cases := map[string]struct {
		values map[string]string
		allow  bool
		fails  bool
	}{
		"unset": {values: nil, allow: true},
		"empty": {values: map[string]string{EnvAllowPlaintext: " "}, allow: true},
		"false": {values: map[string]string{EnvAllowPlaintext: "false"}, allow: false},
		"true":  {values: map[string]string{EnvAllowPlaintext: "TRUE"}, allow: true},
		"typo":  {values: map[string]string{EnvAllowPlaintext: "flase"}, fails: true},
	}
	for name, tc := range cases {
		policy, err := FromEnv(lookup(tc.values))
		if (err != nil) != tc.fails || (!tc.fails && policy.AllowPlaintext != tc.allow) {
			t.Fatalf("%s: %#v %v", name, policy, err)
		}
	}
}

func TestCheckFollowsThePolicy(t *testing.T) {
	open, strict := Policy{AllowPlaintext: true}, Policy{}
	cases := []struct {
		raw          string
		open, strict bool
	}{
		{"https://mcp.example.com/mcp", true, true},
		{"https://mcp.example.com/mcp?team=a", true, true},
		{"http://e2e-mcp.fusion.svc.cluster.local:8080/mcp", true, false},
		{"https://10.0.0.8/mcp", true, false},
		{"https://[::1]/mcp", false, false},
		{"http://169.254.169.254/latest", false, false},
		{"http://10.0.0.8:8080/mcp", true, false},
		{"https://8.8.8.8/mcp", true, true},
		{"ftp://mcp.example.com", false, false},
		{"https://user:pass@mcp.example.com", false, false},
		{"https://mcp.example.com/#x", false, false},
		{"https://mcp.example.com/{{artifact.KEY}}", false, false},
		{"/mcp", false, false},
		{"https://" + strings.Repeat("a", maxURLLength), false, false},
	}
	for _, tc := range cases {
		for policy, want := range map[Policy]bool{open: tc.open, strict: tc.strict} {
			_, err := policy.Check(tc.raw)
			if (err == nil) != want {
				t.Fatalf("%+v %q: err = %v", policy, tc.raw, err)
			}
			if err != nil && !errors.Is(err, ErrRejected) {
				t.Fatalf("%q: error does not wrap ErrRejected: %v", tc.raw, err)
			}
		}
	}
}

func TestAllowsAddress(t *testing.T) {
	cases := map[string][2]bool{
		"8.8.8.8": {true, true}, "10.1.2.3": {true, false}, "192.168.1.1": {true, false}, "100.64.0.1": {false, false},
		"100.100.100.200": {false, false},
		"2001:db8::1":     {true, false}, "127.0.0.1": {false, false}, "::1": {false, false}, "169.254.169.254": {false, false},
		"fe80::1": {false, false}, "0.0.0.0": {false, false}, "224.0.0.1": {false, false}, "::ffff:192.168.1.1": {true, false},
	}
	for raw, want := range cases {
		ip := netip.MustParseAddr(raw)
		if got := [2]bool{(Policy{AllowPlaintext: true}).AllowsAddress(ip), (Policy{}).AllowsAddress(ip)}; got != want {
			t.Fatalf("%s: got %v want %v", raw, got, want)
		}
	}
}
