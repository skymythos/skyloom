package mcpgateway_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	mcpgateway "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

func TestOAuthSecretProjectionFailsClosedOnMalformedContent(t *testing.T) {
	for _, raw := range []string{
		`[`, `[]`, `{"mcpServers":[]}`,
		`{"mcpServers":{"weather":{"auth":false}}}`,
		`{"mcpServers":{"weather":{"auth":{"oauth":[]}}}}`,
		`{"mcpServers":{"weather":{"auth":{"oauth":{"clientSecret":12}}}}}`,
	} {
		_, err := mcpgateway.TransformOAuthSecrets(json.RawMessage(raw), func(string, string) (string, error) {
			t.Fatal("invalid structure reached secret storage callback")
			return "", nil
		})
		if err == nil || mcpgateway.RedactOAuthSecrets(json.RawMessage(raw)) != nil {
			t.Fatalf("malformed public projection returned unsafe source: %s, %v", raw, err)
		}
	}
}

func TestOAuthSecretTransformRetainsCauseWithoutPartialProjection(t *testing.T) {
	failure := errors.New("key service unavailable")
	raw := json.RawMessage(`{"mcpServers":{"weather":{"auth":{"type":"oauth","oauth":{"clientId":"client","clientSecret":"fixture-secret"}}}}}`)
	result, err := mcpgateway.TransformOAuthSecrets(raw, func(name, secret string) (string, error) {
		if name != "weather" || secret != "fixture-secret" {
			t.Fatal("wrong source field passed to secret storage")
		}
		return "", failure
	})
	if !errors.Is(err, failure) || result != nil {
		t.Fatalf("failed secret storage produced a public definition: %s, %v", result, err)
	}
	if !strings.Contains(string(raw), `"clientSecret":"fixture-secret"`) {
		t.Fatal("failed transform mutated input")
	}
}

func TestOAuthTransformDoesNotGuessSecretsFromUnrelatedFieldNames(t *testing.T) {
	for _, raw := range []json.RawMessage{
		nil, json.RawMessage(`{"clientSecret":"documentation"}`),
		json.RawMessage(`{"mcpServers":{"one":{"url":"https://example.test"},"two":{"auth":{"type":"none"}}}}`),
	} {
		result, err := mcpgateway.TransformOAuthSecrets(raw, func(string, string) (string, error) {
			t.Fatal("unrelated field invoked secret storage")
			return "", nil
		})
		if err != nil || string(result) != string(raw) {
			t.Fatalf("non-OAuth document changed: %s, %v", result, err)
		}
	}
}
