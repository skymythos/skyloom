package systemskills

import (
	"sort"
	"testing"
)

func TestBundlesContainPinnedSystemSkillsWithVerifiableDigests(t *testing.T) {
	bundles := Bundles()
	if len(bundles) != 32 {
		t.Fatalf("bundle count = %d, want 32", len(bundles))
	}
	names := make([]string, 0, len(bundles))
	for _, bundle := range bundles {
		names = append(names, bundle.Name)
		if bundle.Version == "" || bundle.Digest != bundleDigest(bundle) {
			t.Fatalf("bundle %#v has invalid version or digest", bundle)
		}
		if len(bundle.Files) == 0 {
			t.Fatalf("bundle %q has no files", bundle.Name)
		}
		for _, file := range bundle.Files {
			if file.Path == "" || len(file.Content) == 0 {
				t.Fatalf("bundle %q has incomplete file %#v", bundle.Name, file)
			}
		}
		if bundle.Name != "skymythos-codegraph" {
			continue
		}
		var foundScript bool
		for _, file := range bundle.Files {
			if file.Path == "scripts/ensure_index.py" && file.Executable {
				foundScript = true
			}
		}
		if !foundScript {
			t.Fatal("skymythos-codegraph omitted its executable index helper")
		}
	}
	sort.Strings(names)
	if names[0] != "lark-approval" {
		t.Fatalf("official Lark Skills are missing: %v", names)
	}
	defaults := names[len(names)-4:]
	if defaults[0] != "skymythos-codegraph" || defaults[1] != "skymythos-connector-authorization" || defaults[2] != "skymythos-kg-query" || defaults[3] != "skymythos-platform-cli" {
		t.Fatalf("unexpected default skills: %v", defaults)
	}
}

func TestBundlesAreIndependentCopies(t *testing.T) {
	first, second := Bundles(), Bundles()
	first[0].Files[0].Content[0] ^= 0xff
	if first[0].Files[0].Content[0] == second[0].Files[0].Content[0] {
		t.Fatal("Bundles returned aliased content")
	}
}

func TestEmbeddedBuiltinDigestsMatchGolden(t *testing.T) {
	expected := map[string]string{
		"skymythos-codegraph":               "acce0f02dadcf965d58fedbdc780262844fa64a1f6f375872a5a98e66066f3fc",
		"skymythos-kg-query":                "5bd54955103458ddc3ff560c582ba6bb45c359c71da293b4ef331a26b3f4550c",
		"skymythos-platform-cli":            "5d5cb10edcb21902f6dc595caae001cc789e6476c493e52bf261873bc58681ae",
		"skymythos-connector-authorization": "006b66fe287a14a9bfd13e534ddd5d0c1fe9ded1f84ec794359853a112eb0970",
	}
	for name, want := range expected {
		bundle, ok := Builtin(name)
		if !ok || bundle.Digest != want {
			t.Fatalf("Builtin(%q) ok=%v digest=%q, want %q", name, ok, bundle.Digest, want)
		}
	}
	authoring := AuthoringSkill()
	const wantAuthoring = "964eca7d09811bd4010732868170822b1a7edb88082398291f5a1bc709317ad4"
	if authoring.Digest != wantAuthoring {
		t.Fatalf("AuthoringSkill digest = %q, want %q", authoring.Digest, wantAuthoring)
	}
}
