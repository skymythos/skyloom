package agentsession

import (
	"encoding/json"
	"strings"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func TestTrustedMCPMetadataOmitsUnversionedAndInvalidIdentities(t *testing.T) {
	t.Parallel()
	servers := []native.MCPServer{{Name: "unversioned", CapabilityID: "asset"}, {Name: "bad", CapabilityID: "bad\nid", ReleaseVersion: "1"}, {Name: "valid", CapabilityID: "asset", ReleaseVersion: "1", CapabilityName: "bad\nname"}}
	got := trustedMCPServers(servers)
	if len(got) != 1 || got[0].Name != "asset" || got[0].Server != "valid" {
		t.Fatalf("invalid identity accepted: %+v", got)
	}
}

func TestTrustedMCPMetadataOmitsCredentials(t *testing.T) {
	t.Parallel()
	got := trustedMCPServers([]native.MCPServer{{Name: "selected-one", CapabilityID: "asset-a", ReleaseVersion: "v3", CapabilityName: "Search", Headers: []native.HTTPHeader{{Name: "Authorization", Value: "secret"}}}})
	if len(got) != 1 || got[0] != (native.MCPToolIdentity{ID: "asset-a", Server: "selected-one", ReleaseVersion: "v3", Name: "Search"}) {
		t.Fatalf("trusted identity changed: %+v", got)
	}
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "secret") || strings.Contains(string(encoded), "Authorization") {
		t.Fatal("MCP credentials entered trusted metadata")
	}
}
