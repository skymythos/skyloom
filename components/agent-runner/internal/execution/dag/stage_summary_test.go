package dagrun

import (
	"strings"
	"testing"
)

func TestValidateResultSummary(t *testing.T) {
	t.Parallel()

	valid := "# Stage Summary\n\n## 结果 / Outcome\n\nCompleted.\n\n## 文件 / Files\n\n- `delivery.md` — delivery notes\n\n## 链接 / Links\n\n- [Merge request](https://git.example.test/mr/42)\n\n## 验证 / Verification\n\n- Checks passed.\n\n## 风险与后续 / Risks and follow-ups\n\n- 无 / None\n"
	artifacts := []ArtifactSnapshot{{Name: "delivery", Path: "delivery.md"}}
	tests := []struct {
		name    string
		result  string
		wantErr string
	}{
		{name: "valid Markdown link", result: valid},
		{name: "explicitly no links", result: strings.Replace(valid, "- [Merge request](https://git.example.test/mr/42)", "- 无 / None", 1)},
		{name: "missing title", result: strings.Replace(valid, "# Stage Summary\n\n", "", 1), wantErr: "missing heading"},
		{name: "out of order", result: strings.Replace(valid, "## 结果 / Outcome", "## 文件 / Files", 1), wantErr: "out of order"},
		{name: "missing artifact", result: strings.Replace(valid, "`delivery.md`", "`other.md`", 1), wantErr: "does not list artifact path"},
		{name: "invalid links", result: strings.Replace(valid, "- [Merge request](https://git.example.test/mr/42)", "- Created a merge request", 1), wantErr: "Markdown link"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := validateResultSummary(test.result, artifacts)
			if test.wantErr == "" && err != nil {
				t.Fatalf("validateResultSummary() error = %v", err)
			}
			if test.wantErr != "" && (err == nil || !strings.Contains(err.Error(), test.wantErr)) {
				t.Fatalf("validateResultSummary() error = %v, want %q", err, test.wantErr)
			}
		})
	}
}
