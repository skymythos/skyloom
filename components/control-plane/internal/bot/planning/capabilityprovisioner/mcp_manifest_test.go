package capabilityprovisioner

import (
	"errors"
	"testing"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
)

func remoteManifest(url string) string {
	return "spec:\n  type: remote\n  url: " + url + "\n"
}

func TestParseMCPManifestFollowsEndpointPolicy(t *testing.T) {
	allow, strict := mcpendpoint.Policy{AllowPlaintext: true}, mcpendpoint.Policy{}
	for name, tc := range map[string]struct {
		policy mcpendpoint.Policy
		url    string
		ok     bool
	}{
		"https under strict":         {strict, "https://mcp.example.test/api", true},
		"http under strict":          {strict, "http://mcp.example.test/api", false},
		"private https under strict": {strict, "https://10.0.0.7/api", false},
		"http under default":         {allow, "http://mcp.internal.svc:8080/api", true},
		"private under default":      {allow, "https://10.0.0.7/api", true},
		"query is never locked":      {allow, "https://mcp.example.test/api?key=1", false},
	} {
		definition, err := parseMCPManifest(remoteManifest(tc.url), tc.policy)
		if (err == nil) != tc.ok {
			t.Fatalf("%s: err=%v", name, err)
		}
		if tc.ok && definition.EndpointPath != "/api" {
			t.Fatalf("%s: endpoint path=%q", name, definition.EndpointPath)
		}
	}
}

func TestFrozenMCPReleaseUsesEndpointPolicyAndChecksIdentity(t *testing.T) {
	capabilities := map[string]capabilityregistry.Capability{"mcp-1": {Kind: capabilityregistry.KindMCP, Name: "tickets", Releases: []capabilityregistry.Release{
		{Version: "1.0.0", Manifest: capabilityregistry.Manifest{Raw: remoteManifest("http://mcp.internal.svc:8080/mcp")}},
		{Version: "2.0.0", Manifest: capabilityregistry.Manifest{Raw: "spec:\n  type: other\n"}},
	}}}
	allow, strict := mcpendpoint.Policy{AllowPlaintext: true}, mcpendpoint.Policy{}
	if _, release, definition, err := frozenMCPRelease(allow, capabilities, "mcp-1", "tickets", "1.0.0"); err != nil || release.Version != "1.0.0" || definition.URL != "http://mcp.internal.svc:8080" {
		t.Fatalf("release=%v definition=%+v err=%v", release, definition, err)
	}
	if _, _, _, err := frozenMCPRelease(strict, capabilities, "mcp-1", "tickets", "1.0.0"); !errors.Is(err, ErrInvalidMCP) {
		t.Fatalf("plain HTTP under strict policy: err=%v", err)
	}
	if _, _, _, err := frozenMCPRelease(allow, capabilities, "mcp-1", "tickets", "2.0.0"); !errors.Is(err, ErrInvalidMCP) {
		t.Fatalf("unknown manifest type: err=%v", err)
	}
	for _, args := range [][3]string{{"missing", "tickets", "1.0.0"}, {"mcp-1", "other-name", "1.0.0"}, {"mcp-1", "tickets", "9.9.9"}} {
		if _, _, _, err := frozenMCPRelease(allow, capabilities, args[0], args[1], args[2]); !errors.Is(err, ErrCapabilityDigest) {
			t.Fatalf("%v: err=%v", args, err)
		}
	}
}
