package automation

import "testing"

func TestRegistrySkillProjectionUsesStableUUIDv5(t *testing.T) {
	const capabilityID = "workspace_private:ws:skill:notes"
	asset := RegistrySkillAssetID(capabilityID)
	if asset != "01f307e1-e8bf-57d4-837d-c041dbf69e67" {
		t.Fatalf("asset ID = %s", asset)
	}
	if other := RegistrySkillAssetID("workspace_private:other:skill:notes"); other == asset {
		t.Fatal("same-name skills from different workspaces share a projection")
	}
	if release := RegistrySkillReleaseID(capabilityID, "1.0.0"); release != "123792e3-8cca-580d-a8d8-5975e1350d9f" {
		t.Fatalf("release ID = %s", release)
	}
	if _, err := ParseCapabilityRef("skill/" + asset + "@1.0.0"); err != nil {
		t.Fatal(err)
	}
}
