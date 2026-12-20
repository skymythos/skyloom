package interaction

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"
)

// ErrDeliveryNotSent 仅在明确尚未调用供应商时返回，允许原目标安全重试。
var ErrDeliveryNotSent = errors.New("notification not sent")

// NotificationEvent 是来源已经持久观察到的事实；Revision 必须单调递增。
type NotificationEvent struct {
	WorkspaceID     string `json:"workspaceId"`
	RecipientUserID string `json:"recipientUserId"`
	SourceKey       string `json:"sourceKey"`
	ItemID          string `json:"itemId"`
	Revision        int64  `json:"revision"`
	Title           string `json:"title"`
	Detail          string `json:"detail"`
}

// DeliveryTarget 来自显式规则和有效绑定。Key 是稳定目标身份，不是最近活动位置。
type DeliveryTarget struct {
	DestinationKind string `json:"destinationKind"`
	ExternalActorID string `json:"externalActorId,omitempty"`
	BindingRevision uint64 `json:"bindingRevision,omitempty"`
	Key             string `json:"key"`
	Channel         string `json:"channel"`
	UserID          string `json:"userId"`
	Provider        string `json:"provider,omitempty"`
	TenantID        string `json:"tenantId,omitempty"`
	ChatID          string `json:"chatId,omitempty"`
}
type NotificationDelivery struct {
	ID           string
	Event        NotificationEvent
	Target       DeliveryTarget
	State        string
	SentRevision int64
	Attempts     int
	LeaseToken   string
	Receipt      json.RawMessage
	Recovered    bool
}

// DeliveryPolicy 同时负责当前业务接收资格、用户偏好与目标绑定；错误不能退化为默认广播。
type DeliveryPolicy interface {
	Targets(context.Context, NotificationEvent) ([]DeliveryTarget, error)
	AuthorizeDelivery(context.Context, NotificationDelivery) error
}
type DeliveryStore interface {
	PlanDeliveries(context.Context, NotificationEvent, []DeliveryTarget) error
	ClaimDelivery(context.Context, time.Duration) (NotificationDelivery, error)
	FinishDelivery(context.Context, NotificationDelivery, string, json.RawMessage, string, time.Duration) error
}

// DeliverySender 成功必须返回最终持久凭据；下游仅入队应返回 ErrUnavailable。
// ReplaySafe 表示相同 ID/目标重放不会生成新消息。否则超时与进程恢复保留 unknown。
type DeliverySender interface {
	SendNotification(context.Context, NotificationDelivery) (json.RawMessage, error)
	ReplaySafe() bool
}

// DeliveryReconciler 只读核对已持久最终凭据，不能借核对重新发送未知消息。
type DeliveryReconciler interface {
	ReconcileNotification(context.Context, NotificationDelivery) (json.RawMessage, bool, error)
}
type DeliveryService struct {
	store   DeliveryStore
	policy  DeliveryPolicy
	senders map[string]DeliverySender
}

func NewDeliveryService(store DeliveryStore, policy DeliveryPolicy, senders map[string]DeliverySender) (*DeliveryService, error) {
	if store == nil || policy == nil || len(senders) == 0 {
		return nil, ErrInvalid
	}
	copySenders := make(map[string]DeliverySender, len(senders))
	for key, sender := range senders {
		if key == "" || sender == nil {
			return nil, ErrInvalid
		}
		copySenders[key] = sender
	}
	return &DeliveryService{store, policy, copySenders}, nil
}

// Plan 固化首次目标集合；后续同来源修订只更新已规划目标，不补发历史到新绑定。
func (s *DeliveryService) Plan(ctx context.Context, event NotificationEvent) error {
	if !validText(event.WorkspaceID, 200) || !validText(event.SourceKey, 240) || !validText(event.ItemID, 200) || event.Revision <= 0 || !validText(event.Title, 1000) || len(event.Detail) > 16000 {
		return ErrInvalid
	}
	targets, err := s.policy.Targets(ctx, event)
	if err != nil {
		return err
	}
	for index, t := range targets {
		canonical, err := CanonicalDeliveryTarget(t)
		if err != nil {
			return err
		}
		if s.senders[canonical.Channel] == nil {
			return ErrInvalid
		}
		targets[index] = canonical
	}
	return s.store.PlanDeliveries(ctx, event, targets)
}

// ProcessOne 每目标独立运行；只有有凭据的发送才 delivered，撤权不影响其他目标。
func (s *DeliveryService) ProcessOne(ctx context.Context) (bool, error) {
	d, err := s.store.ClaimDelivery(ctx, time.Minute)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	deliveryCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	state, code := "failed", "delivery_unavailable"
	var receipt json.RawMessage
	sender := s.senders[d.Target.Channel]
	if err = s.policy.AuthorizeDelivery(deliveryCtx, d); err != nil {
		if errors.Is(err, ErrForbidden) {
			state, code = "suppressed", "recipient_ineligible"
		}
	} else if sender != nil {
		if d.Recovered && !sender.ReplaySafe() {
			state, code = "unknown", "delivery_unconfirmed"
			if reconciler, ok := sender.(DeliveryReconciler); ok {
				var confirmed bool
				receipt, confirmed, err = reconciler.ReconcileNotification(deliveryCtx, d)
				if err == nil && confirmed && validPayload(receipt) {
					state, code = "delivered", ""
				}
			}
		} else {
			sendCtx, cancel := context.WithTimeout(deliveryCtx, 30*time.Second)
			receipt, err = sender.SendNotification(sendCtx, d)
			cancel()
			if err == nil && validPayload(receipt) {
				state, code = "delivered", ""
			} else if !sender.ReplaySafe() && !errors.Is(err, ErrDeliveryNotSent) {
				state, code = "unknown", "delivery_unconfirmed"
			}
		}
	}
	if deliveryCtx.Err() != nil {
		state, code = "failed", "delivery_timeout"
		if sender != nil && !sender.ReplaySafe() {
			state = "unknown"
		}
	}
	if state != "delivered" {
		receipt = nil
	}
	return true, s.store.FinishDelivery(ctx, d, state, receipt, code, time.Duration(min(d.Attempts*d.Attempts, 300))*time.Second)
}

// CanonicalDeliveryTarget 把服务端目标事实规范化为去重身份，任意客户端Key不能改变目的地。
func CanonicalDeliveryTarget(t DeliveryTarget) (DeliveryTarget, error) {
	if !validText(t.UserID, 200) {
		return t, ErrInvalid
	}
	if t.Channel == "web" {
		if t.DestinationKind != "user_inbox" || t.Provider != "" || t.TenantID != "" || t.ChatID != "" || t.BindingRevision != 0 || t.ExternalActorID != "" {
			return t, ErrInvalid
		}
	} else {
		if !validText(t.Channel, 100) || t.Provider != t.Channel || !validText(t.TenantID, 200) || !validText(t.ChatID, 200) || t.BindingRevision == 0 || !validText(t.ExternalActorID, 200) || (t.DestinationKind != "direct_message" && t.DestinationKind != "group_thread") {
			return t, ErrInvalid
		}
	}
	prior := t.Key
	t.Key = ""
	raw, _ := json.Marshal(t)
	sum := sha256.Sum256(raw)
	t.Key = "target:" + hex.EncodeToString(sum[:])
	if prior != "" && prior != t.Key {
		return t, ErrInvalid
	}
	return t, nil
}
