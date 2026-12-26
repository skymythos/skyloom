package workspaceagent

import (
	"strings"
	"testing"
)

func TestDeriveConversationStickyRecipient(t *testing.T) {
	emp := &MessageAgent{Kind: "role_agent", AgentAssetID: "agent-1", SessionID: "rs-1", DisplayName: "研发助手"}
	skybot := &MessageAgent{Kind: "assistant", AgentAssetID: platformAssistantAssetID, SessionID: "bot-1", DisplayName: "SkyBot"}

	if got := deriveConversationStickyRecipient([]Message{
		{Role: "user", Text: "hello skybot"},
		{Role: "assistant", Text: "hi"},
		{Role: "user", Text: "@研发助手 帮忙查日志", Recipient: emp},
		{Role: "assistant", Text: "好的"},
	}); got == nil || got.SessionID != "rs-1" {
		t.Fatalf("mixed conversation ending with employee = %#v, want rs-1", got)
	}

	if got := deriveConversationStickyRecipient([]Message{
		{Role: "user", Text: "@研发助手 hi", Recipient: emp},
		{Role: "user", Text: "switch back to skybot"},
	}); got != nil {
		t.Fatalf("conversation switched back to skybot = %#v, want nil", got)
	}

	if got := deriveConversationStickyRecipient([]Message{
		{Role: "user", Text: "@研发助手 hi", Recipient: emp},
		{Role: "user", Text: "to platform assistant", Recipient: skybot},
	}); got != nil {
		t.Fatalf("conversation targeting platform assistant = %#v, want nil", got)
	}

	builtinAssistant := &MessageAgent{Kind: "assistant", AgentAssetID: PlatformAssistantEmployeeID, SessionID: "bot-2", DisplayName: "平台助手"}
	if got := deriveConversationStickyRecipient([]Message{
		{Role: "user", Text: "@研发助手 hi", Recipient: emp},
		{Role: "user", Text: "to builtin platform assistant", Recipient: builtinAssistant},
	}); got != nil {
		t.Fatalf("conversation targeting builtin platform assistant = %#v, want nil", got)
	}
}

func TestEmployeeInstructionsAcceptChineseUpToMaxRunes(t *testing.T) {
	instructions := strings.Repeat("中", 30000) // 90,000 UTF-8 bytes, < 65,536 runes
	if !validEmployeeFields("调研专员", "描述", instructions) {
		t.Fatal("expected 30,000 Chinese runes to pass validEmployeeFields")
	}
	payload := `{"workspaceId":"ws-1","assetName":"agent-123","displayName":"调研专员","instructions":"` + instructions + `"}`
	if !validEmployeeFormPayload([]byte(payload), "ws-1") {
		t.Fatal("expected validEmployeeFormPayload to accept payload > 32 KiB and <= 256 KiB")
	}
}
