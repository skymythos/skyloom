package schedule

import (
	"strings"
	"testing"
)

func TestPromptHintEnforcesZeroToolGatekeepingForCapabilityInquiry(t *testing.T) {
	t.Parallel()
	for _, fromIM := range []bool{false, true} {
		hint := PromptHint(fromIM)
		for _, want := range []string{"0 次工具调用", "你能帮我创建一个定时任务吗？", "任务内容、执行时间和频率", "skybot_schedule__v1"} {
			if !strings.Contains(hint, want) {
				t.Fatalf("PromptHint(%v) missing %q: %s", fromIM, want, hint)
			}
		}
	}
}
