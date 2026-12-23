package systemskills

import (
	"slices"
	"strings"
	"testing"
)

func TestPlatformDocsMetaAndIsolation(t *testing.T) {
	meta := PlatformDocsMeta()
	if meta.Name != PlatformDocsSkillName || meta.Version == "" || meta.Digest == "" || len(meta.Files) != 0 {
		t.Fatalf("unexpected platform docs meta: %+v", meta)
	}

	bundle := PlatformDocsSkill()
	if bundle.Name != PlatformDocsSkillName || bundle.Version != meta.Version || bundle.Digest != meta.Digest || len(bundle.Files) < 90 {
		t.Fatalf("unexpected platform docs bundle: name=%q version=%q files=%d", bundle.Name, bundle.Version, len(bundle.Files))
	}

	paths := PlatformDocsPaths()
	for _, required := range []string{"SKILL.md", "SOURCE.txt", "zh/im-integration/feishu.md", "zh/features/platform-assistant.md", "en/im-integration/feishu.md"} {
		if !slices.Contains(paths, required) {
			t.Fatalf("missing required doc path %q", required)
		}
	}

	skillMD, ok := PlatformDocsFile("SKILL.md")
	if !ok || len([]rune(string(skillMD.Content))) >= 16000 {
		t.Fatalf("SKILL.md invalid or too large: ok=%v runes=%d", ok, len([]rune(string(skillMD.Content))))
	}
	if !strings.Contains(string(skillMD.Content), "zh/im-integration/feishu.md") {
		t.Fatalf("SKILL.md missing feishu guide entry")
	}

	// Verify caller mutation cannot corrupt cached store.
	skillMD.Content[0] ^= 0xff
	bundle.Files[0].Content[0] ^= 0xff
	paths[0] = "tampered"

	freshFile, ok := PlatformDocsFile("SKILL.md")
	if !ok || strings.HasPrefix(string(freshFile.Content), "tampered") || freshFile.Content[0] == skillMD.Content[0] {
		t.Fatal("cached SKILL.md content was mutated")
	}
	if PlatformDocsPaths()[0] != "SKILL.md" {
		t.Fatal("cached paths slice was mutated")
	}
}

func TestPlatformDocsRejectsTraversalAndStaysOutsideSandboxDefaults(t *testing.T) {
	for _, invalid := range []string{"", "../SKILL.md", "/SKILL.md", "zh/../SKILL.md", "zh\\im-integration\\feishu.md", "missing.md"} {
		if _, ok := PlatformDocsFile(invalid); ok {
			t.Fatalf("expected invalid path %q to be rejected", invalid)
		}
	}
	for _, bundle := range Bundles() {
		if bundle.Name == PlatformDocsSkillName {
			t.Fatalf("platform docs %q must not be in Bundles()", bundle.Name)
		}
	}
	for _, bundle := range DefaultBundles() {
		if bundle.Name == PlatformDocsSkillName {
			t.Fatalf("platform docs %q must not be in DefaultBundles()", bundle.Name)
		}
	}
}
