package workspaceagent_test

import (
	"strings"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
)

func TestGroupInstructionIncludesFrozenReceptionLimits(t *testing.T) {
	context := workspaceagent.SharedGroupContext{Snapshot: gc.Snapshot{SnapshotID: "snapshot", Digest: "digest", CutoffSeq: 71, Summary: "早期讨论摘要", CoverageGaps: []string{"mentions_only"}, Messages: []gc.Event{{Text: "实际收到的消息"}}}}
	instruction, err := workspaceagent.GroupInstruction(context)
	if err != nil {
		t.Fatal(err)
	}
	if instruction.Version != "71" || instruction.Digest != "digest" || !strings.Contains(instruction.Content, `"coverageGaps":["mentions_only"]`) || !strings.Contains(instruction.Content, "不能据此声称掌握完整群历史") {
		t.Fatal("model instruction lost reception boundary", instruction.Content)
	}
}
