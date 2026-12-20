package application

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	skillbundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
)

func TestEmployeePreviewSkillBoundaryReasons(t *testing.T) {
	t.Parallel()
	principal := previewTestPrincipal()
	ref := employee.CapabilityRef{Kind: "skill", Name: "cite", Version: "1.0.0", Digest: "sha256:skill-digest", AssetID: "skill-id"}
	cases := []struct {
		name      string
		preview   employeePreview
		workspace string
		ref       employee.CapabilityRef
		want      string
	}{
		{name: "workspace required", preview: employeePreview{skills: previewFixtureSkills()}, ref: ref, want: "workspace_required"},
		{name: "registry unavailable", preview: employeePreview{}, workspace: "ws", ref: ref, want: "skill_registry_unavailable"},
		{name: "legacy list failure", preview: employeePreview{skills: &previewSkillsFixture{listErr: errors.New("registry down")}}, workspace: "ws", ref: employee.CapabilityRef{Kind: "skill", Name: "cite", Version: "1.0.0"}, want: "skill_unavailable"},
		{name: "legacy not found", preview: employeePreview{skills: &previewSkillsFixture{}}, workspace: "ws", ref: employee.CapabilityRef{Kind: "skill", Name: "missing", Version: "1.0.0"}, want: "skill_not_found"},
		{name: "bundle forbidden", preview: employeePreview{skills: &previewSkillsFixture{bundleErr: capabilityregistry.ErrForbidden}}, workspace: "ws", ref: ref, want: "skill_forbidden"},
		{name: "bundle yanked", preview: employeePreview{skills: &previewSkillsFixture{bundleErr: capabilityregistry.ErrYanked}}, workspace: "ws", ref: ref, want: "skill_yanked"},
		{name: "bundle invalid", preview: employeePreview{skills: &previewSkillsFixture{bundleErr: capabilityregistry.ErrInvalid}}, workspace: "ws", ref: ref, want: "skill_invalid"},
		{name: "digest mismatch", preview: employeePreview{skills: previewFixtureSkills()}, workspace: "ws", ref: employee.CapabilityRef{Kind: "skill", Name: "cite", Version: "1.0.0", Digest: "sha256:other", AssetID: "skill-id"}, want: "skill_digest_mismatch"},
		{name: "empty content", preview: employeePreview{skills: &previewSkillsFixture{bundle: capabilityregistry.InstallableSkillBundle{Name: "cite", SHA256: "skill-digest", Files: []skillbundle.File{{Path: "link", Mode: os.ModeSymlink | 0o777, Content: []byte("x")}}}}}, workspace: "ws", ref: ref, want: "skill_content_empty"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			text, dependency := tc.preview.previewSkill(t.Context(), principal, tc.workspace, tc.ref)
			if text != "" || dependency.Status != "unavailable" || dependency.Reason != tc.want {
				t.Fatalf("text=%q dependency=%+v want reason=%q", text, dependency, tc.want)
			}
		})
	}
}

func TestEmployeePreviewResolvesLegacySkillIgnoringYankedRelease(t *testing.T) {
	t.Parallel()
	yankedAt := time.Now()
	skills := &previewSkillsFixture{
		items: []capabilityregistry.Capability{
			{ID: "yanked", Name: "cite", Releases: []capabilityregistry.Release{{Version: "1.0.0", YankedAt: &yankedAt}}},
			{ID: "active", Name: "cite", Releases: []capabilityregistry.Release{{Version: "1.0.0"}}},
		},
		bundle: capabilityregistry.InstallableSkillBundle{SHA256: "skill-digest", Files: []skillbundle.File{{Path: "SKILL.md", Mode: 0o644, Content: []byte("核对来源")}}},
	}
	preview := employeePreview{skills: skills}
	text, dependency := preview.previewSkill(t.Context(), previewTestPrincipal(), "ws", employee.CapabilityRef{Kind: "skill", Name: "cite", Version: "1.0.0", Digest: "sha256:skill-digest"})
	if dependency.Status != "connected" || !strings.Contains(text, "核对来源") {
		t.Fatalf("text=%q dependency=%+v", text, dependency)
	}
	if len(skills.requests) != 1 || skills.requests[0].CapabilityID != "active" {
		t.Fatalf("bundle requests = %#v", skills.requests)
	}
}

func TestEmployeePreviewSkillsReportsRolesAndDeduplicatesLimits(t *testing.T) {
	t.Parallel()
	request := employee.PreviewRequest{
		Configuration: employee.Configuration{
			Capabilities: []employee.CapabilityRef{
				{Kind: "role", Name: "ignored"},
				{Kind: "mcp", Name: "search", Version: "1.0.0"},
				{Kind: "mcp", Name: "search", Version: "1.0.0"},
			},
			Roles: []string{"reviewer"},
		},
	}
	text, dependencies, limitations := (employeePreview{}).previewSkills(t.Context(), previewTestPrincipal(), request)
	if text != "" || len(dependencies) != 2 {
		t.Fatalf("text=%q dependencies=%#v", text, dependencies)
	}
	joined := strings.Join(limitations, ",")
	if strings.Count(joined, "mcp_not_connected") != 1 || !strings.Contains(joined, "roles_not_connected") {
		t.Fatalf("limitations = %#v", limitations)
	}
}

func TestEmployeePreviewTruncatesCombinedSkillContentAtRuneBoundary(t *testing.T) {
	t.Parallel()
	content := strings.Repeat("界", 10*1024)
	skills := &previewSkillsFixture{bundle: capabilityregistry.InstallableSkillBundle{SHA256: "digest", Files: []skillbundle.File{{Path: "SKILL.md", Mode: 0o644, Content: []byte(content)}}}}
	request := employee.PreviewRequest{ExecutionScope: employee.ExecutionScope{WorkspaceID: "ws"}, Configuration: employee.Configuration{Capabilities: []employee.CapabilityRef{
		{Kind: "skill", Name: "one", Version: "1.0.0", AssetID: "one"},
		{Kind: "skill", Name: "two", Version: "1.0.0", AssetID: "two"},
		{Kind: "skill", Name: "three", Version: "1.0.0", AssetID: "three"},
	}}}
	text, dependencies, limitations := (employeePreview{skills: skills}).previewSkills(t.Context(), previewTestPrincipal(), request)
	if len(text) > previewSkillBytes || !utf8.ValidString(text) {
		t.Fatalf("text bytes=%d valid=%v", len(text), utf8.ValidString(text))
	}
	if !strings.Contains(strings.Join(limitations, ","), "skill_content_truncated") {
		t.Fatalf("limitations = %#v dependencies = %#v", limitations, dependencies)
	}
	if got := truncatePreviewText("a"+strings.Repeat("界", 10), 4); got != "a界" {
		t.Fatalf("truncate = %q", got)
	}
	if got := truncatePreviewText("short", 10); got != "short" {
		t.Fatalf("short truncate = %q", got)
	}
}

func TestEmployeePreviewSkillFilesFiltersNonRegularAndInvalidFiles(t *testing.T) {
	t.Parallel()
	files := []skillbundle.File{
		{Path: "dir", Mode: os.ModeDir | 0o755, Content: []byte("dir")},
		{Path: "empty", Mode: 0o644},
		{Path: "binary", Mode: 0o644, Content: []byte{0xff}},
		{Path: "large", Mode: 0o644, Content: []byte(strings.Repeat("a", previewSkillFileBytes+1))},
		{Path: "SKILL.md", Mode: 0o644, Content: []byte("正文")},
	}
	text := previewSkillFiles(employee.CapabilityRef{Name: "cite", Version: "1.0.0"}, files)
	if text != "## Skill cite@1.0.0\n### SKILL.md\n正文" {
		t.Fatalf("text = %q", text)
	}
	if got := previewSkillFiles(employee.CapabilityRef{Name: "cite", Version: "1.0.0"}, files[:4]); got != "" {
		t.Fatalf("filtered text = %q", got)
	}
}

func TestPreviewSkillReasonMapsRegistryFailures(t *testing.T) {
	t.Parallel()
	cases := map[error]string{
		capabilityregistry.ErrForbidden: "skill_forbidden",
		capabilityregistry.ErrNotFound:  "skill_not_found",
		capabilityregistry.ErrYanked:    "skill_yanked",
		capabilityregistry.ErrInvalid:   "skill_invalid",
		errors.New("other"):             "skill_unavailable",
	}
	for err, want := range cases {
		if got := previewSkillReason(err); got != want {
			t.Fatalf("reason(%v) = %q, want %q", err, got, want)
		}
	}
}

func TestPreviewSystemPromptAndModelRef(t *testing.T) {
	t.Parallel()
	request := employee.PreviewRequest{Configuration: employee.Configuration{Instructions: " 先核对 ", Responsibility: " 来源 ", Roles: nil}}
	if got := previewSystemPrompt(request, "skill body"); got != "先核对\n\n职责：来源\n\n可用 Skill 内容：\nskill body" {
		t.Fatalf("prompt = %q", got)
	}
	if got := previewSystemPrompt(request, ""); strings.Contains(got, "可用 Skill") {
		t.Fatalf("prompt = %q", got)
	}
	if previewModelRef(nil) != nil {
		t.Fatal("nil model ref converted")
	}
	ref := previewModelRef(&employee.ModelRef{GatewayID: "gateway", Model: "model"})
	if ref == nil || ref.GatewayID != "gateway" || ref.Model != "model" {
		t.Fatalf("model ref = %#v", ref)
	}
	if got := appendPreviewLimit([]string{"a"}, "a"); len(got) != 1 {
		t.Fatalf("limit duplicated: %#v", got)
	}
}
