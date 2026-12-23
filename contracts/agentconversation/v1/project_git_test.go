package agentconversationv1

import "testing"

func TestProjectBaseBranch(t *testing.T) {
	for _, tc := range []struct{ instructions, want string }{
		{"项目资料，没有指定主分支", ""},
		{"主分支: develop", "develop"},
		{"项目约定\n- 主分支：`release/next`\n使用 PR 交付", "release/next"},
		{"Default branch = master", "master"},
		{"主分支为 trunk", "trunk"},
		{"base branch: develop\n主分支: develop", "develop"},
	} {
		t.Run(tc.instructions, func(t *testing.T) {
			got, err := ProjectBaseBranch(tc.instructions)
			if err != nil || got != tc.want {
				t.Fatalf("branch=%q err=%v want=%q", got, err, tc.want)
			}
		})
	}
	for _, invalid := range []string{"主分支:", "主分支：  ", "Default branch =", "主分支: main\n主分支: develop", "主分支: --all", "主分支: feature/../main", "主分支: main extra", "主分支: .private/main", "主分支: refs/heads/dev.lock/next", "主分支: @"} {
		if _, err := ProjectBaseBranch(invalid); err == nil {
			t.Errorf("invalid declaration accepted: %q", invalid)
		}
	}
}
