package automation

import (
	"strings"
	"testing"
)

const testAsset = "0b6f2c1e-7a4d-4c1b-9f3e-2d5a6b7c8d9e"

func TestCapabilityRefRoundTrip(t *testing.T) {
	for _, kind := range []string{CapabilitySkill, CapabilityCLI, CapabilityMCP} {
		raw := kind + "/" + testAsset + "@1.2.3-rc.1"
		ref, err := ParseCapabilityRef(raw)
		if err != nil || ref.String() != raw || ref.AssetID != testAsset || ref.Version != "1.2.3-rc.1" {
			t.Fatalf("%s: %#v %v", raw, ref, err)
		}
		if ref.Package() != (kind != CapabilityMCP) {
			t.Fatalf("%s: package = %v", kind, ref.Package())
		}
	}
	for _, raw := range []string{"", "skill/" + testAsset, "tool/" + testAsset + "@1.0.0", "skill/not-a-uuid@1.0.0", "e2e-skill@1.0.0", "skill/" + strings.ToUpper(testAsset) + "@1.0.0"} {
		if _, err := ParseCapabilityRef(raw); err == nil {
			t.Fatalf("%q accepted", raw)
		}
	}
}

// 步骤的能力引用必须合法、同一资产只出现一次，并且发布时每个引用都已锁定。
func TestNodeCapabilitiesAreValidatedAndLocked(t *testing.T) {
	skill, cli := "skill/"+testAsset+"@1.0.0", "cli/"+testAsset+"@2.0.0"
	def := testDefinition()
	def.Graph.WorkNodes[0].Capabilities = []string{skill, cli}
	if _, err := Freeze(def, nil); err == nil || !strings.Contains(err.Error(), "unresolved") {
		t.Fatalf("unlocked capability accepted: %v", err)
	}
	digest := strings.Repeat("a", 64)
	revision, err := Freeze(def, []Capability{{Kind: CapabilitySkill, Ref: skill, SHA256: digest}, {Kind: CapabilityCLI, Ref: cli, SHA256: digest}})
	if err != nil {
		t.Fatal(err)
	}
	if err = Verify(revision); err != nil {
		t.Fatal(err)
	}
	for _, refs := range [][]string{{"skill/bad@1.0.0"}, {skill, "skill/" + testAsset + "@1.0.1"}} {
		def.Graph.WorkNodes[0].Capabilities = refs
		if _, err := ValidateGraph(def.Graph); err == nil {
			t.Fatalf("%v accepted", refs)
		}
	}
	if _, err := Freeze(testDefinition(), []Capability{{Kind: "tool", Ref: skill, SHA256: digest}}); err == nil {
		t.Fatal("unknown lock kind accepted")
	}
}

func TestCapabilityDownloadsURL(t *testing.T) {
	for _, base := range []string{"http://cp:8080/internal/capabilities", "http://cp:8080/internal/capabilities/"} {
		if got := (CapabilityDownloads{BaseURL: base}).URL("abc"); got != "http://cp:8080/internal/capabilities/abc" {
			t.Fatalf("URL = %q", got)
		}
	}
}
