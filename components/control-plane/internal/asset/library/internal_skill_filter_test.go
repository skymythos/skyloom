package assetlibrary

import "testing"

func TestIsHiddenInternalSkillAsset(t *testing.T) {
	cases := []struct {
		name string
		kind Kind
		want bool
	}{
		{"trained-012345678901234567890", KindSkill, true},
		{"formed-012345678901234567890", KindSkill, true},
		{"employee-abc123-cultivation-aa11-bb22", KindSkill, true},
		{"normal-skill", KindSkill, false},
		{"trained-012345678901234567890", KindMCP, false},
	}
	for _, tc := range cases {
		if got := isHiddenInternalSkillAsset(Asset{Kind: tc.kind, Name: tc.name}); got != tc.want {
			t.Fatalf("isHiddenInternalSkillAsset(%q, %q) = %v, want %v", tc.kind, tc.name, got, tc.want)
		}
	}
}
