package sessiontools

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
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
	source := api.InstructionSource{Name: "billing-audit", Version: "v3", Digest: "sha256:test", Files: []api.InstructionFile{{Path: "SKILL.md", Content: []byte(strings.Repeat("文", 16001)), Executable: true}}}
	listing, err := ReadFrozenSkillSource(source, SkillRead{SkillID: "skill"})
	if err != nil || string(listing) != `{"digest":"sha256:test","files":["SKILL.md"],"version":"v3"}` {
		t.Fatalf("listing=%s err=%v", listing, err)
	}
	for _, candidatePath := range []string{"SKILL.md", "./SKILL.md", ".agents/skills/billing-audit/SKILL.md"} {
		page, readErr := ReadFrozenSkillSource(source, SkillRead{SkillID: "skill", Path: candidatePath})
		if readErr != nil {
			t.Fatalf("read %s failed: %v", candidatePath, readErr)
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
			t.Fatalf("page metadata for %s=%+v", candidatePath, result)
		}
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
