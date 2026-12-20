package skybotpersonalv1

import (
	"strings"
	"testing"
)

func TestPersonalModelIdentitiesSeparateCredentialsAndProviders(t *testing.T) {
	seen := map[string]bool{}
	for _, id := range []string{"claude-subscription", "claude-api-key", "qwen-subscription", "deepseek-api-key"} {
		encoded := NativeModelID(id, "same-model")
		resourceID, model, err := ParseNativeModelID(encoded)
		if err != nil || resourceID != id || model != "same-model" || seen[encoded] {
			t.Fatalf("identity %q: %q, %q, %v", encoded, resourceID, model, err)
		}
		if runtime, ok := NativeRuntime(encoded); !ok || runtime != strings.Split(id, "-")[0] {
			t.Fatalf("runtime %q, %v for %s", runtime, ok, id)
		}
		seen[encoded] = true
	}
}

func TestMalformedPersonalModelsNeverResolveToAnotherRuntime(t *testing.T) {
	for _, id := range []string{"native:", "native:claude-subscription:!", NativeModelID("unknown-subscription", "model"), NativeModelID("claude-subscription", strings.Repeat("x", 65))} {
		if runtime, ok := NativeRuntime(id); ok {
			t.Fatalf("invalid identity %s resolved to %s", id, runtime)
		}
	}
}
