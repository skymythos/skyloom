package runnerv1

import "testing"

func TestOpaqueContractConstantsAreVersioned(t *testing.T) {
	for name, value := range map[string]string{
		"capability": CapabilityLockSchema,
		"toolchain":  ToolchainLockSchema,
		"memory":     PersonalMemoryLockSchema,
	} {
		if len(value) < 3 || value[len(value)-3:] != "/v1" {
			t.Fatalf("%s schema %q is not explicitly versioned", name, value)
		}
	}
	if OpaqueJSONMediaType != "application/json" {
		t.Fatalf("opaque media type = %q", OpaqueJSONMediaType)
	}
}
