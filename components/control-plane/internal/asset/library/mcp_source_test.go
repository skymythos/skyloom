package assetlibrary_test

import (
	"encoding/json"
	"errors"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
	"reflect"
	"strings"
	"testing"
)

func TestMCPSourceSupportsOpenAPIAndOAuthArtifactSecret(t *testing.T) {
	raw := json.RawMessage(`{"mcpServers":{"tools":{"type":"openapi","url":"https://api.example.test","document":"openapi: 3.1.0\ninfo: {title: tools, version: '1'}\npaths: {}","auth":{"type":"oauth","oauth":{"clientId":"public-client","clientSecret":"{{artifact.CLIENT_SECRET}}","authorizationUrl":"https://auth.example.test/authorize","tokenUrl":"https://auth.example.test/token","scopes":["read"]}},"allowedTools":[]}}}`)
	if err := assetlibrary.ValidateMCPContent(raw, mcpendpoint.Policy{}); err != nil {
		t.Fatal(err)
	}
	keys, err := assetlibrary.MCPArtifactKeys(raw)
	if err != nil || !reflect.DeepEqual(keys, []string{"CLIENT_SECRET"}) {
		t.Fatalf("keys=%v err=%v", keys, err)
	}
}
func TestMCPSourceRejectsMixedOrSecretDefinitions(t *testing.T) {
	for _, server := range []string{
		`{"type":"stdio","url":"https://api.example.test"}`,
		`{"type":"remote_mcp","url":"https://api.example.test","document":"openapi: 3.1.0"}`,
		`{"type":"openapi","document":"openapi: 3.1.0","documentUrl":"https://api.example.test/openapi"}`,
		`{"type":"openapi","document":"not openapi"}`,
		`{"type":"openapi","documentUrl":"https://{{artifact.HOST}}/api"}`,
		`{"url":"https://api.example.test","auth":{"type":"oauth","oauth":{"clientSecret":"literal-secret"}}}`,
		`{"url":"https://api.example.test","auth":{"type":"oauth","oauth":{"tokenUrl":"http://auth.example.test"}}}`,
		`{"url":"https://api.example.test","auth":{"type":"header","oauth":{}}}`,
		`{"url":"https://api.example.test","auth":{"type":"header"}}`,
		`{"url":"https://api.example.test","auth":{"type":"none"},"headers":{"Authorization":"{{artifact.TOKEN}}"}}`,
		`{"url":"https://api.example.test","auth":{"type":"oauth"},"headers":{"Authorization":"{{artifact.TOKEN}}"}}`,
		`{"url":"https://api.example.test","allowedTools":["same","same"]}`,
		`{"url":"https://api.example.test","mcpGateway":true}`,
	} {
		raw := json.RawMessage(`{"mcpServers":{"tools":` + server + `}}`)
		if err := assetlibrary.ValidateMCPContent(raw, mcpendpoint.Policy{}); !errors.Is(err, assetlibrary.ErrInvalid) {
			t.Fatalf("accepted %s: %v", server, err)
		}
	}
}

func TestMCPOAuthClientIDUsesExactArtifactReference(t *testing.T) {
	for _, test := range []struct {
		value string
		valid bool
	}{
		{"public-client", true}, {"{{artifact.CLIENT_ID}}", true},
		{"prefix-{{artifact.CLIENT_ID}}", false}, {"{{platform.CLIENT_ID}}", false},
		{"{{artifact.CLIENT_ID}}{{artifact.OTHER}}", false}, {strings.Repeat("a", 2049), false},
	} {
		t.Run(test.value[:min(len(test.value), 40)], func(t *testing.T) {
			raw := json.RawMessage(`{"mcpServers":{"tools":{"url":"https://api.example.test","auth":{"type":"oauth","oauth":{"clientId":` + string(assetlibrary.MustJSON(test.value)) + `}}}}}`)
			err := assetlibrary.ValidateMCPContent(raw, mcpendpoint.Policy{})
			if (err == nil) != test.valid {
				t.Fatalf("valid=%v err=%v", test.valid, err)
			}
			if test.value == "{{artifact.CLIENT_ID}}" {
				keys, err := assetlibrary.MCPArtifactKeys(raw)
				if err != nil || !reflect.DeepEqual(keys, []string{"CLIENT_ID"}) {
					t.Fatal(keys, err)
				}
			}
		})
	}
}
