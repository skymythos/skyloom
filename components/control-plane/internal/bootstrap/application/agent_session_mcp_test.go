package application

import "testing"

func TestAgentSessionMCPRequiresReplicaIPAndValidPort(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		ip, address string
		valid       bool
	}{
		{"10.0.0.2", ":8082", true}, {"::1", "[::]:8082", true},
		{"", ":8082", false}, {"fusion-control-plane", ":8082", false},
		{"0.0.0.0", ":8082", false}, {"10.0.0.2", ":0", false},
		{"10.0.0.2", ":70000", false}, {"10.0.0.2", "8082", false},
	} {
		registry, err := newAgentSessionMCP(tc.ip, tc.address)
		if (err == nil) != tc.valid || (registry != nil) != tc.valid {
			t.Fatalf("%+v: registry=%v err=%v", tc, registry, err)
		}

	}
}
