package agentsservice

import (
	"context"
	"fmt"
	"slices"
	"unicode/utf8"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// 结果去向的检查代码。Check 和发布用 AdmissionError 返回它们。
const (
	// CodeDeliverTargetUnavailable 表示没有配置 IM 群绑定，所以不能检查结果去向。
	CodeDeliverTargetUnavailable = "deliver_target_unavailable"
	// CodeDeliverTargetInvalid 表示结果去向不是本工作区中已启用的群绑定。
	CodeDeliverTargetInvalid = "deliver_target_invalid"
)

// maxConclusionBytes 是终态事件中结论文本的上限。
const maxConclusionBytes = 2 << 10

// GroupChats 列出一个工作区中可以接收结果的去向。EnabledGroupChats 含已启用的群和
// 「我和机器人的私聊」。KnownUserTargets 是已经给机器人发过消息的成员 open_id。
// 没有配置 IM 时，Service.GroupChats 为 nil。端口不使用 conversation 的类型，因为
// conversation 的测试导入本包，直接导入会形成循环。
type GroupChats interface {
	EnabledGroupChats(ctx context.Context, workspaceID string) ([]string, error)
	KnownUserTargets(ctx context.Context, workspaceID string) ([]string, error)
}

// validateDeliverTo 检查定义的结果去向：去向为空时通过。会话去向必须是本工作区中
// 已启用的群或私聊绑定；成员去向必须是已知发送者。发送时还要再次检查权限。
func (s *Service) validateDeliverTo(ctx context.Context, def automation.Definition) error {
	if def.DeliverTo == nil {
		return nil
	}
	if def.DeliverTo.PlatformBotID != "" {
		return s.validatePlatformDelivery(ctx, def.WorkspaceID, *def.DeliverTo)
	}
	kind, id, ok := deliverKind(def.DeliverTo)
	if !ok {
		return refuse(CodeDeliverTargetInvalid, "", "")
	}
	if s.GroupChats == nil {
		return refuse(CodeDeliverTargetUnavailable, "", "")
	}
	known, err := s.knownDeliverIDs(ctx, def.WorkspaceID, kind)
	if err != nil {
		return err
	}
	if slices.Contains(known, id) {
		return nil
	}
	return refuse(CodeDeliverTargetInvalid, "", id)
}

// deliverKind 报告去向是会话还是成员。两者都空或都有值时 ok 为 false。
func deliverKind(target *automation.DeliverTarget) (kind, id string, ok bool) {
	if target == nil {
		return "", "", false
	}
	chat, user := target.ExternalChatID, target.ExternalUserID
	switch {
	case chat != "" && user == "":
		return "chat", chat, true
	case user != "" && chat == "":
		return "user", user, true
	default:
		return "", "", false
	}
}

func (s *Service) knownDeliverIDs(ctx context.Context, workspaceID, kind string) ([]string, error) {
	var (
		ids []string
		err error
	)
	if kind == "user" {
		ids, err = s.GroupChats.KnownUserTargets(ctx, workspaceID)
	} else {
		ids, err = s.GroupChats.EnabledGroupChats(ctx, workspaceID)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	return ids, nil
}

// freezeDeliverTo 在准入时从 revision 复制结果去向。
func freezeDeliverTo(run *automation.Run, revision automation.Revision) {
	run.DeliverTo = revision.Definition.DeliverTo
}

// addDelivery 保留结论和失败原因；静默成功不携带去向，避免进入 IM 发件箱。
func addDelivery(data map[string]any, run automation.Run) {
	suppressed := run.NotificationSuppressed()
	if suppressed {
		delete(data, "notifications")
	}
	if run.Origin != nil && !suppressed {
		data["origin"], data["executionGeneration"] = run.Origin, runGeneration(run)
	}
	if run.DeliverTo != nil && !suppressed {
		data["deliverTo"] = run.DeliverTo
		if run.DeliverTo.PlatformBotID != "" {
			data["executionGeneration"] = runGeneration(run)
		}
	}
	_, conclusion := run.Conclusion()
	data["conclusion"] = truncateUTF8(conclusion, maxConclusionBytes)
	data["failure"] = truncateUTF8(run.Failure, maxConclusionBytes)
	if !suppressed && (run.DeliverTo != nil || run.Origin != nil) {
		data["activeMillis"], data["usage"] = run.ActiveMillis, run.TotalUsage()
		data["conclusionTruncated"] = len(conclusion) > maxConclusionBytes
	}
}

// truncateUTF8 把文本截断到最多 limit 字节，不切断多字节字符。
func truncateUTF8(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit]
}
