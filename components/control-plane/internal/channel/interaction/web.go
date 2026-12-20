// Package interaction 适配渠道视图和回调；业务资格与决定归公共交互服务。
package interaction

import (
	"context"
	"encoding/json"
	core "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/interaction"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/userstate"
)

// WebInboxSender 只有userstate写入成功才确认投递；同sourceKey重投保留已读事实。
type WebInboxSender struct {
	Service *userstate.Service
	Items   *core.ItemService
}

func (WebInboxSender) ReplaySafe() bool { return true }
func (s WebInboxSender) SendNotification(ctx context.Context, d core.NotificationDelivery) (json.RawMessage, error) {
	if s.Service == nil || d.Target.Channel != "web" || d.Target.DestinationKind != "user_inbox" {
		return nil, core.ErrInvalid
	}
	title, detail := "审核事项有更新", "请查看当前审核状态和处理记录。"
	if s.Items != nil {
		item, err := s.Items.GetItem(ctx, core.Scope{WorkspaceID: d.Event.WorkspaceID, ActorUserID: d.Target.UserID}, d.Event.ItemID)
		if err != nil {
			return nil, err
		}
		title = item.Title
		detail = itemSummary(item)
	}
	n, err := s.Service.CreateNotification(ctx, userstate.CreateNotificationRequest{UserID: d.Target.UserID, WorkspaceID: d.Event.WorkspaceID, SourceKey: d.Event.SourceKey, Target: &userstate.NotificationTarget{Kind: "item", ID: d.Event.ItemID, WorkspaceID: d.Event.WorkspaceID}, Kind: "approval", Title: title, Detail: detail})
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]string{"notificationId": n.ID})
}

// itemSummary 仅映射来源明确返回的决定，不把运行成功或接收成功描述为验收完成。
func itemSummary(item core.Item) string {
	if item.Freshness == "stale" {
		return "审核状态暂未更新，请稍后查看。"
	}
	var outcome struct {
		Decision string `json:"decision"`
	}
	_ = json.Unmarshal(item.DomainOutcome, &outcome)
	switch outcome.Decision {
	case "approve":
		return "审核已通过，等待继续。"
	case "request_changes":
		return "已要求修改，请查看审核记录。"
	case "reject":
		return "审核已拒绝，请查看审核记录。"
	case "timeout":
		return "审核已到期。"
	}
	switch item.State {
	case "pending":
		return "有待处理的交付审核，请查看当前依据。"
	case "resolved":
		return "审核已有处理记录。"
	default:
		return "审核请求已变化，请查看当前记录。"
	}
}
