package agentconversation

import (
	"context"
	"database/sql"
	"strconv"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// AppendMemberMCPProgress 将成员帧和用量事实原子持久化；mcp 来自受控执行器的冻结能力锁，
// 不接受会话 RPC 或原生帧自行声明的绑定。普通 AppendNative 不产生该可信用量事实。
func (s *Store) AppendMemberMCPProgress(ctx context.Context, ws, conv, id, member string, event native.Event, mcp []native.MCPToolIdentity) error {
	if !validID(member) || event.Kind == "completed" || event.Kind == "failed" {
		return ErrInvalid
	}
	return s.appendNativeBatch(ctx, ws, conv, id, member, []native.Event{event}, mcp)
}

func appendMemberMCPUsage(ctx context.Context, tx *sql.Tx, conv string, turn *api.Turn, event native.Event, mcp []native.MCPToolIdentity, now time.Time) error {
	identity := event.MCP
	if event.Kind != "tool" || identity == nil || event.ToolID == "" || !memberMCPInvocationStatus(event.Status) {
		return nil
	}
	binding, found := frozenMemberMCPIdentity(*identity, mcp)
	if !found {
		return nil
	}
	record := native.RuntimeUsageEvent{SchemaVersion: 1, EventID: turn.ID + ":mcp:" + strconv.FormatUint(event.Sequence, 10), Kind: native.RuntimeUsageMemberMCP, ID: binding.ID, Name: binding.Name, Version: binding.ReleaseVersion, CallID: event.ToolID, Status: event.Status}
	stored := api.Event{TurnID: turn.ID, Sequence: turn.NextEventSequence, Type: native.RuntimeUsageEventType, Data: encode(record), OccurredAt: now}
	turn.NextEventSequence++
	_, err := appendEvent(ctx, tx, conv, stored)
	return err
}

func frozenMemberMCPIdentity(identity native.MCPToolIdentity, mcp []native.MCPToolIdentity) (native.MCPToolIdentity, bool) {
	for _, binding := range mcp {
		if binding.ID != "" && binding.ReleaseVersion != "" && binding.ID == identity.ID && binding.ReleaseVersion == identity.ReleaseVersion && binding.Server == identity.Server {
			return binding, true
		}
	}
	return native.MCPToolIdentity{}, false
}

func memberMCPInvocationStatus(status string) bool {
	switch status {
	case "in_progress", "completed", "failed", "canceled", "cancelled":
		return true
	default:
		return false
	}
}
