package workspaceagent

import (
	"context"
	"log/slog"
	"os"
	"strings"
)

func logWakeCacheErr(ctx context.Context, op string, err error) {
	if err != nil {
		slog.WarnContext(ctx, "wake cache best-effort operation failed", "op", op, "error", err)
	}
}

func listPendingConversationsLogged(ctx context.Context, list func(context.Context, string, string) ([]Conversation, error), userID, workspaceID string) []Conversation {
	pending, err := list(ctx, userID, workspaceID)
	logWakeCacheErr(ctx, "list_pending_new_conversations", err)
	return pending
}

// EnvConversationPGAuthority 控制是否启用控制面 PG 作为对话唯一权威并绕过旧沙盒冷唤醒目录缓存（migrations 047..048）。
const EnvConversationPGAuthority = "FUSION_CONVERSATION_PG_AUTHORITY"

// ShouldBypassSandboxWakeCache 报告是否已切换至控制面 PG 对话权威，从而无需依赖旧沙盒冷唤醒缓存胶水。
func ShouldBypassSandboxWakeCache(lookup func(string) (string, bool)) bool {
	if lookup == nil {
		lookup = os.LookupEnv
	}
	raw, ok := lookup(EnvConversationPGAuthority)
	return ok && strings.EqualFold(strings.TrimSpace(raw), "true")
}
