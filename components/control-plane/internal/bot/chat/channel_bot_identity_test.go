package workspaceagent_test

import (
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"strings"
	"testing"
	"time"
)

func TestChannelBotDisplayNameContextAndSanitization(t *testing.T) {
	t.Parallel()
	if got := workspaceagent.ChannelBotDisplayNameFromContext(t.Context()); got != "" {
		t.Fatalf("empty context = %q, want empty", got)
	}
	if got := workspaceagent.CleanBotDisplayName("  「Yolo」\n\t\r "); got != "Yolo" {
		t.Fatalf("CleanBotDisplayName() = %q, want %q", got, "Yolo")
	}
	longName := strings.Repeat("龙", workspaceagent.MaxChannelBotDisplayNameRunes+10)
	if got := workspaceagent.CleanBotDisplayName(longName); len([]rune(got)) != workspaceagent.MaxChannelBotDisplayNameRunes {
		t.Fatalf("len([]rune(%q)) = %d, want %d", got, len([]rune(got)), workspaceagent.MaxChannelBotDisplayNameRunes)
	}

	ctx := workspaceagent.WithChannelBotDisplayName(t.Context(), "「Yolo」")
	if got := workspaceagent.ChannelBotDisplayNameFromContext(ctx); got != "Yolo" {
		t.Fatalf("context bot name = %q, want %q", got, "Yolo")
	}
	// 空白名称不得覆盖上下文中已识别出的机器人名称。
	if got := workspaceagent.ChannelBotDisplayNameFromContext(workspaceagent.WithChannelBotDisplayName(ctx, " \n\t「」 ")); got != "Yolo" {
		t.Fatalf("blank overwrite = %q, want %q", got, "Yolo")
	}
	if got := workspaceagent.ChannelBotDisplayNameFromContext(workspaceagent.WithChannelBotDisplayName(ctx, "SkyDev")); got != "SkyDev" {
		t.Fatalf("updated bot name = %q, want %q", got, "SkyDev")
	}
}

func TestBuildWakeIntakeRecordPreservesChannelBotName(t *testing.T) {
	t.Parallel()
	record, err := workspaceagent.BuildWakeIntakeRecord(
		"user-1",
		workspaceagent.SubmitTurnRequest{
			WorkspaceID:      "ws-1",
			Text:             "hello",
			IdempotencyKey:   "idem-1",
			ConversationType: workspaceagent.ConversationTypeAgentSession,
			RuntimeID:        "pi",
		},
		testModelLock,
		workspaceagent.AgentSessionSelection{AgentBotID: workspaceagent.FusionBotAgentID, Revision: 1},
		true,
		"  「Yolo」\n",
		time.Unix(100, 0).UTC(),
	)
	if err != nil {
		t.Fatalf("buildWakeIntakeRecord() error = %v", err)
	}
	if record.ChannelBotName != "Yolo" {
		t.Fatalf("record.ChannelBotName = %q, want %q", record.ChannelBotName, "Yolo")
	}
}
