package assetlibrary_test

import (
	"encoding/json"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"testing"
)

func TestManagedRoleAssetUsesExactCurrentRelease(t *testing.T) {
	role := json.RawMessage(`{"agentKind":"fusion_managed_role","schemaVersion":"v1","name":"reviewer","description":"Review","version":"1.0.0","instructions":"Review changes"}`)
	external := json.RawMessage(`{"name":"External","version":"1.0.0"}`)
	for _, test := range []struct {
		name  string
		asset assetlibrary.Asset
		want  bool
	}{
		{"draft", assetlibrary.Asset{Kind: assetlibrary.KindAgent, Draft: &assetlibrary.Draft{Content: role}}, true},
		{"non agent", assetlibrary.Asset{Kind: assetlibrary.KindMCP, Draft: &assetlibrary.Draft{Content: role}}, false},
		{"missing release cannot use draft", assetlibrary.Asset{Kind: assetlibrary.KindAgent, LatestVersion: "1.0.0", Draft: &assetlibrary.Draft{Content: role}}, false},
		{"external release cannot use managed draft", assetlibrary.Asset{Kind: assetlibrary.KindAgent, LatestVersion: "1.0.0", Draft: &assetlibrary.Draft{Content: role}, Releases: []assetlibrary.Release{{Version: "1.0.0", Content: external}}}, false},
		{"current release", assetlibrary.Asset{Kind: assetlibrary.KindAgent, LatestVersion: "1.0.0", Releases: []assetlibrary.Release{{Version: "0.9.0", Content: external}, {Version: "1.0.0", Content: role}}}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := assetlibrary.IsManagedRoleAsset(test.asset); got != test.want {
				t.Fatalf("got %v, want %v", got, test.want)
			}
		})
	}
}
