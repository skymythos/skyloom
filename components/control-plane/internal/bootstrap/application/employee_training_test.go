package application

import (
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
	"testing"
)

func TestTrainingPreservesOtherCapabilities(t *testing.T) {
	t.Parallel()
	original := []assetlibrary.ManagedCapabilityReference{{Kind: "mcp", Name: "lookup", Version: "1.0.0", Digest: "lookup"}, {Kind: "skill", Name: "review", Version: "1.0.0", Digest: "old"}}
	result, err := trainedRoleRefs(original, []employeelearning.Artifact{{Kind: "skill", Name: "review", Version: "2.0.0", Digest: "new"}})
	if err != nil || len(result) != 2 || result[0] != original[0] || result[1].Digest != "new" || original[1].Digest != "old" {
		t.Fatalf("updated refs: %#v %v", result, err)
	}
}
