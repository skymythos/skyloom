package skills

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
)

func TestBuildCatalogExcludesAppsAndRewritesCLIInstructions(t *testing.T) {
	cat := BuildCatalog()
	names := cat.Names()
	if len(names) == 0 {
		t.Fatal("expected non-empty adapted Lark skills catalog")
	}
	for _, name := range names {
		if name == "lark-apps" {
			t.Fatal("lark-apps must be excluded from lark-mcp skills")
		}
	}
	raw, mimeType, ok := cat.Read("lark-shared", "SKILL.md")
	if !ok || mimeType != "text/markdown" {
		t.Fatalf("missing lark-shared SKILL.md (ok=%v, mime=%s)", ok, mimeType)
	}
	text := string(raw)
	if strings.Contains(text, "requires.bins") || strings.Contains(text, "--as bot") {
		t.Fatalf("adapted SKILL.md retains raw CLI-only directives")
	}
	if !strings.Contains(text, "MCP Execution Mode") {
		t.Fatalf("adapted SKILL.md missing MCP mapping notice")
	}
	for _, manifest := range cat.Manifests() {
		for _, res := range manifest.Resources {
			data, _, found := cat.ReadURI(res.URI)
			if !found {
				t.Fatalf("resource %s unreadable", res.URI)
			}
			sum := sha256.Sum256(data)
			if hex.EncodeToString(sum[:]) != res.SHA256 {
				t.Fatalf("digest mismatch on %s", res.URI)
			}
		}
	}
}
