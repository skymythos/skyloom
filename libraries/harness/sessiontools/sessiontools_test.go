package sessiontools

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/systemskills"
)

func TestValidatePresentationBoundaries(t *testing.T) {
	valid := json.RawMessage(`{"schemaVersion":"fusion.ui/1","catalogVersion":"fusion.console/1","workspaceId":"trusted","spec":{"root":{"component":"Metric","key":"score","props":{"label":"评分","value":79}}}}`)
	got, ok := ValidatePresentation(valid)
	if !ok || strings.Contains(string(got), "workspaceId") {
		t.Fatalf("validated result=%s valid=%v", got, ok)
	}
	for name, input := range map[string]json.RawMessage{
		"oversize":               json.RawMessage(strings.Repeat("x", 64<<10+1)),
		"unknown component":      json.RawMessage(`{"schemaVersion":"fusion.ui/1","catalogVersion":"fusion.console/1","spec":{"root":{"component":"Button","key":"button"}}}`),
		"duplicate sibling keys": json.RawMessage(`{"schemaVersion":"fusion.ui/1","catalogVersion":"fusion.console/1","spec":{"root":{"component":"Stack","key":"root","children":[{"component":"Row","key":"same"},{"component":"Row","key":"same"}]}}}`),
	} {
		t.Run(name, func(t *testing.T) {
			if result, valid := ValidatePresentation(input); valid || result != nil {
				t.Fatalf("result=%s valid=%v", result, valid)
			}
		})
	}
}

func TestReadFrozenSkillSourceListingPagingAndErrors(t *testing.T) {
	source := api.InstructionSource{Version: "v3", Digest: "sha256:test", Files: []api.InstructionFile{{Path: "SKILL.md", Content: []byte(strings.Repeat("文", 16001)), Executable: true}}}
	listing, err := ReadFrozenSkillSource(source, SkillRead{SkillID: "skill"})
	if err != nil || string(listing) != `{"digest":"sha256:test","files":["SKILL.md"],"version":"v3"}` {
		t.Fatalf("listing=%s err=%v", listing, err)
	}
	page, err := ReadFrozenSkillSource(source, SkillRead{SkillID: "skill", Path: "SKILL.md"})
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Content    string `json:"content"`
		NextOffset int    `json:"nextOffset"`
		Complete   bool   `json:"complete"`
		Executable bool   `json:"executable"`
		Version    string `json:"version"`
		Digest     string `json:"digest"`
	}
	if err := json.Unmarshal(page, &result); err != nil {
		t.Fatal(err)
	}
	if len([]rune(result.Content)) != 16000 || result.NextOffset != 16000 || result.Complete || !result.Executable || result.Version != "v3" || result.Digest != "sha256:test" {
		t.Fatalf("page metadata=%+v", result)
	}
	if _, err := ReadFrozenSkillSource(source, SkillRead{Path: "../SKILL.md"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("path traversal error=%v", err)
	}
	if _, err := ReadFrozenSkillSource(source, SkillRead{Path: "SKILL.md", Offset: 16002}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("offset error=%v", err)
	}
	if _, err := ReadFrozenSkillSource(source, SkillRead{Offset: -1}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("negative offset error=%v", err)
	}
	invalidUTF8 := api.InstructionSource{Files: []api.InstructionFile{{Path: "bad.txt", Content: []byte{0xff}}}}
	if _, err := ReadFrozenSkillSource(invalidUTF8, SkillRead{Path: "bad.txt"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("UTF-8 error=%v", err)
	}
}

func TestReadFrozenSkillSourceHydratesEmbeddedPlatformDocs(t *testing.T) {
	source := api.InstructionSource{
		Kind:    "system_skill",
		ID:      systemskills.PlatformDocsSkillID,
		Name:    "SkyMythos Platform Docs",
		Enabled: true,
	}

	listingRaw, err := ReadFrozenSkillSource(source, SkillRead{SkillID: systemskills.PlatformDocsSkillID})
	if err != nil {
		t.Fatalf("listing embedded platform docs failed: %v", err)
	}
	var listing struct {
		Files   []string `json:"files"`
		Version string   `json:"version"`
		Digest  string   `json:"digest"`
	}
	if err := json.Unmarshal(listingRaw, &listing); err != nil {
		t.Fatal(err)
	}
	if len(listing.Files) == 0 || listing.Version == "" || listing.Digest == "" {
		t.Fatalf("unexpected listing metadata: %+v", listing)
	}
	if !slices.Contains(listing.Files, "SKILL.md") {
		t.Fatalf("expected SKILL.md in listing files, got %v", listing.Files)
	}

	for _, relPath := range []string{"SKILL.md", "zh/im-integration/feishu.md"} {
		pageRaw, err := ReadFrozenSkillSource(source, SkillRead{SkillID: systemskills.PlatformDocsSkillID, Path: relPath})
		if err != nil {
			t.Fatalf("read embedded platform doc %q failed: %v", relPath, err)
		}
		var page struct {
			Path    string `json:"path"`
			Content string `json:"content"`
		}
		if err := json.Unmarshal(pageRaw, &page); err != nil {
			t.Fatal(err)
		}
		if page.Path != relPath || strings.TrimSpace(page.Content) == "" {
			t.Fatalf("unexpected doc page %q: %+v", relPath, page)
		}
	}

	for _, missing := range []string{"../SKILL.md", "zh/non-existent-doc.md"} {
		if _, err := ReadFrozenSkillSource(source, SkillRead{SkillID: systemskills.PlatformDocsSkillID, Path: missing}); !errors.Is(err, ErrNotFound) {
			t.Fatalf("expected ErrNotFound for %q, got %v", missing, err)
		}
	}
}
