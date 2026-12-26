package sandboxsecrets

import "testing"

func TestLookupEnvFallbackAndProtection(t *testing.T) {
	t.Cleanup(func() {
		mu.Lock()
		vault = nil
		loaded = false
		mu.Unlock()
	})
	t.Setenv("FUSION_DIAGNOSTIC_ROOT_PEM", "root-pem")
	t.Setenv("FUSION_DIAGNOSTIC_IDENTITY_JSON", `{"kind":"development"}`)
	t.Setenv("FUSION_PROJECT_MEMORY_TOKEN", "should-not-leak")
	Set(map[string]string{
		"FUSION_DIAGNOSTIC_BOOTSTRAP_KEY": "bootstrap-key",
	})
	if v, ok := LookupEnv("FUSION_DIAGNOSTIC_BOOTSTRAP_KEY"); !ok || v != "bootstrap-key" {
		t.Fatalf("expected protected vault hit, got %q %v", v, ok)
	}
	if v, ok := LookupEnv("FUSION_PROJECT_MEMORY_TOKEN"); ok || v != "" {
		t.Fatalf("expected missing protected var to stay hidden, got %q %v", v, ok)
	}
	if v, ok := LookupEnv("FUSION_DIAGNOSTIC_ROOT_PEM"); !ok || v != "root-pem" {
		t.Fatalf("expected non-protected env fallback, got %q %v", v, ok)
	}
	if v, ok := LookupEnv("FUSION_DIAGNOSTIC_IDENTITY_JSON"); !ok || v != `{"kind":"development"}` {
		t.Fatalf("expected non-protected identity fallback, got %q %v", v, ok)
	}
	Delete("FUSION_DIAGNOSTIC_BOOTSTRAP_KEY")
	if v, ok := LookupEnv("FUSION_DIAGNOSTIC_BOOTSTRAP_KEY"); ok || v != "" {
		t.Fatalf("expected deleted protected var to be gone, got %q %v", v, ok)
	}
}
