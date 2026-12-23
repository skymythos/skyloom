package assetlibrary_test

import (
	"errors"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	assetlibrarytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/assetlibrarytest"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
)

func TestMCPContentFollowsEndpointPolicy(t *testing.T) {
	plain := []byte(`{"mcpServers":{"x":{"url":"http://mcp.internal.svc:8080/mcp"}}}`)
	private := []byte(`{"mcpServers":{"x":{"url":"https://10.0.0.5/mcp"}}}`)
	secure := []byte(`{"mcpServers":{"x":{"url":"https://mcp.example.test/mcp"}}}`)
	allow, strict := mcpendpoint.Policy{AllowPlaintext: true}, mcpendpoint.Policy{}
	for name, tc := range map[string]struct {
		policy  mcpendpoint.Policy
		content []byte
		ok      bool
	}{
		"http allowed by default":       {allow, plain, true},
		"private IP allowed by default": {allow, private, true},
		"http rejected when off":        {strict, plain, false},
		"private IP rejected when off":  {strict, private, false},
		"https allowed when off":        {strict, secure, true},
	} {
		_, _, err := assetlibrary.NormalizeContent(assetlibrary.KindMCP, tc.content, tc.policy)
		if tc.ok && err != nil || !tc.ok && !errors.Is(err, assetlibrary.ErrInvalid) {
			t.Fatalf("%s: err=%v", name, err)
		}
	}
}

func TestMCPArtifactKeysIgnoreEndpointSwitch(t *testing.T) {
	keys, err := assetlibrary.MCPArtifactKeys([]byte(`{"mcpServers":{"x":{"url":"http://mcp.internal.svc/mcp","headers":{"Authorization":"Bearer {{artifact.TOKEN}}"}}}}`))
	if err != nil || len(keys) != 1 || keys[0] != "TOKEN" {
		t.Fatalf("keys=%v err=%v", keys, err)
	}
}

func TestSettersRejectNilValidators(t *testing.T) {
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	if service.SetAgentCapabilityValidator(nil) == nil || service.SetAgentModelRecommendationValidator(nil) == nil {
		t.Fatal("nil validators must be rejected")
	}
}

func TestUseMCPPolicyOverridesDefault(t *testing.T) {
	service, _ := assetlibrary.New(assetlibrarytest.NewMemoryRepository())
	if !service.MCPPolicyForTest().AllowPlaintext {
		t.Fatal("default must allow plaintext")
	}
	service.UseMCPPolicy(mcpendpoint.Policy{})
	if service.MCPPolicyForTest().AllowPlaintext {
		t.Fatal("policy was not replaced")
	}
}
