package assetlibrary_test

import (
	"encoding/json"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"testing"
)

func TestManagedAssetReferencesKeepUUIDIdentityAndRejectSkillNameCollisions(t *testing.T) {
	parsed, err := assetlibrary.ParseAgentContent(managedRoleContent())
	if err != nil {
		t.Fatal(err)
	}
	role := *parsed.ManagedRole
	one, two := "0b6f2c1e-7a4d-4c1b-9f3e-2d5a6b7c8d9e", "1b6f2c1e-7a4d-4c1b-9f3e-2d5a6b7c8d9e"
	ref := role.CapabilityRefs[1]
	ref.AssetID = one
	role.CapabilityRefs = []assetlibrary.ManagedCapabilityReference{ref}
	assert := func(want bool) {
		t.Helper()
		raw, _ := json.Marshal(role)
		got, e := assetlibrary.ParseAgentContent(raw)
		if (e == nil) != want {
			t.Fatalf("parse: %s: %v", raw, e)
		}
		if want && got.ManagedRole.CapabilityRefs[0].AssetID != one {
			t.Fatal("asset ID lost")
		}
	}
	assert(true)
	other := ref
	other.AssetID = two
	role.CapabilityRefs = append(role.CapabilityRefs, other)
	assert(true)
	role.CapabilityRefs[1].AssetID = one
	assert(false)
	role.CapabilityRefs = []assetlibrary.ManagedCapabilityReference{ref}
	role.CapabilityRefs[0].AssetID = "not-a-uuid"
	assert(false)
	ref.Kind = "skill"
	other = ref
	other.AssetID = two
	role.CapabilityRefs = []assetlibrary.ManagedCapabilityReference{ref, other}
	assert(false)
}
