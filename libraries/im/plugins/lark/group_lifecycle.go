package lark

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	lark "github.com/larksuite/oapi-sdk-go/v3"
	larkevent "github.com/larksuite/oapi-sdk-go/v3/event"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
)

type operatorUnionCache struct {
	mu     sync.RWMutex
	byOpen map[string]string
}

func (c *operatorUnionCache) record(openID, unionID string) {
	oid, uid := strings.TrimSpace(openID), strings.TrimSpace(unionID)
	if oid == "" || uid == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.byOpen == nil {
		c.byOpen = make(map[string]string, 64)
	} else if len(c.byOpen) >= 4096 {
		clear(c.byOpen)
	}
	c.byOpen[oid] = uid
}

func (c *operatorUnionCache) lookup(openID string) string {
	oid := strings.TrimSpace(openID)
	if oid == "" {
		return ""
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.byOpen[oid]
}

func (adapter *SDKAdapter) resolveOperatorUnionID(ctx context.Context, openID string) string {
	if adapter == nil {
		return ""
	}
	if cached := adapter.unionCache.lookup(openID); cached != "" {
		return cached
	}
	if adapter.resolveUnionByOID == nil {
		return ""
	}
	resolved := strings.TrimSpace(adapter.resolveUnionByOID(ctx, strings.TrimSpace(openID)))
	if resolved != "" {
		adapter.unionCache.record(openID, resolved)
	}
	return resolved
}

func newChatNameResolver(client *lark.Client) func(context.Context, string) string {
	if client == nil {
		return nil
	}
	return func(ctx context.Context, chatID string) string {
		if chatID == "" {
			return ""
		}
		reqCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		resp, err := client.Im.Chat.Get(reqCtx, larkim.NewGetChatReqBuilder().ChatId(chatID).Build())
		if err != nil || resp == nil || !resp.Success() || resp.Data == nil {
			return ""
		}
		return strings.TrimSpace(derefString(resp.Data.Name))
	}
}

func (adapter *SDKAdapter) resolveGroupChatName(ctx context.Context, chatID string) string {
	if adapter == nil || strings.TrimSpace(chatID) == "" {
		return ""
	}
	if cached := adapter.chatNameCache.lookup(chatID); cached != "" {
		return cached
	}
	if adapter.resolveChatName == nil {
		return ""
	}
	resolved := strings.TrimSpace(adapter.resolveChatName(ctx, strings.TrimSpace(chatID)))
	if resolved != "" {
		adapter.chatNameCache.record(chatID, resolved)
	}
	return resolved
}

func (adapter *SDKAdapter) handleChatBotAdded(ctx context.Context, event *larkim.P2ChatMemberBotAddedV1) error {
	if adapter.config.GroupLifecycle == nil {
		return nil
	}
	if event == nil || event.EventV2Base == nil || event.Event == nil || event.Event.ChatId == nil {
		return imgateway.ErrInvalid
	}
	header := event.EventV2Base.Header
	receiverTenant, err := adapter.authorizeEventHeader(header)
	if err != nil {
		return err
	}
	chat := strings.TrimSpace(*event.Event.ChatId)
	if chat == "" {
		return imgateway.ErrInvalid
	}
	chatName := strings.TrimSpace(derefString(event.Event.Name))
	if chatName != "" {
		adapter.chatNameCache.record(chat, chatName)
	} else {
		chatName = adapter.resolveGroupChatName(ctx, chat)
	}
	return adapter.config.GroupLifecycle(ctx, imgateway.GroupLifecycleEvent{
		Provider: adapter.config.Provider, TenantID: adapter.config.TenantID, ReceiverTenantKey: receiverTenant,
		AppID: adapter.config.AppID, ExternalChatID: chat, ChatName: chatName, EventID: header.EventID, Kind: imgateway.GroupLifecycleBotAdded,
	})
}

func (adapter *SDKAdapter) authorizeEventHeader(header *larkevent.EventHeader) (string, error) {
	if header == nil || strings.TrimSpace(header.EventID) == "" {
		return "", imgateway.ErrInvalid
	}
	if header.AppID != adapter.config.AppID {
		return "", imgateway.ErrForbidden
	}
	headerTenant := strings.TrimSpace(header.TenantKey)
	if adapter.roleModeEnabled() {
		if !adapter.roleGateOpen() {
			return "", imgateway.ErrIdentityUnverified
		}
		return headerTenant, nil
	}
	if headerTenant != "" && headerTenant != adapter.config.TenantID {
		return "", imgateway.ErrForbidden
	}
	return "", nil
}

func (adapter *SDKAdapter) handleChatDisbanded(ctx context.Context, event *larkim.P2ChatDisbandedV1) error {
	if adapter.config.GroupLifecycle == nil {
		return nil
	}
	if !validDisbandedEvent(event) {
		return imgateway.ErrInvalid
	}
	header := event.EventV2Base.Header
	receiverTenant, err := adapter.authorizeEventHeader(header)
	if err != nil {
		return err
	}
	chat := strings.TrimSpace(*event.Event.ChatId)
	if chat == "" {
		return imgateway.ErrInvalid
	}
	return adapter.config.GroupLifecycle(ctx, imgateway.GroupLifecycleEvent{
		Provider: adapter.config.Provider, TenantID: adapter.config.TenantID, ReceiverTenantKey: receiverTenant,
		AppID: adapter.config.AppID, ExternalChatID: chat, EventID: header.EventID, Kind: imgateway.GroupLifecycleDisbanded,
	})
}

func (adapter *SDKAdapter) handleChatBotRemoved(ctx context.Context, event *larkim.P2ChatMemberBotDeletedV1) error {
	if adapter.config.GroupLifecycle == nil {
		return nil
	}
	if event == nil || event.EventV2Base == nil || event.Event == nil || event.Event.ChatId == nil {
		return imgateway.ErrInvalid
	}
	header := event.EventV2Base.Header
	receiverTenant, err := adapter.authorizeEventHeader(header)
	if err != nil {
		return err
	}
	chat := strings.TrimSpace(*event.Event.ChatId)
	if chat == "" {
		return imgateway.ErrInvalid
	}
	return adapter.config.GroupLifecycle(ctx, imgateway.GroupLifecycleEvent{
		Provider: adapter.config.Provider, TenantID: adapter.config.TenantID, ReceiverTenantKey: receiverTenant,
		AppID: adapter.config.AppID, ExternalChatID: chat, EventID: header.EventID, Kind: imgateway.GroupLifecycleBotRemoved,
	})
}

func (adapter *SDKAdapter) handleMessageRecalled(ctx context.Context, event *larkim.P2MessageRecalledV1) error {
	if adapter.config.MessageLifecycle == nil {
		return nil
	}
	if event == nil || event.EventV2Base == nil || event.Event == nil || event.Event.ChatId == nil || event.Event.MessageId == nil {
		return imgateway.ErrInvalid
	}
	header := event.EventV2Base.Header
	receiverTenant, err := adapter.authorizeEventHeader(header)
	if err != nil {
		return err
	}
	chat := strings.TrimSpace(*event.Event.ChatId)
	msgID := strings.TrimSpace(*event.Event.MessageId)
	if chat == "" || msgID == "" {
		return imgateway.ErrInvalid
	}
	return adapter.config.MessageLifecycle(ctx, imgateway.MessageLifecycleEvent{
		Provider: adapter.config.Provider, TenantID: adapter.config.TenantID, ReceiverTenantKey: receiverTenant,
		AppID: adapter.config.AppID, ExternalChatID: chat, ExternalMessageID: msgID, EventID: header.EventID, Kind: imgateway.MessageLifecycleRecalled,
	})
}

func validDisbandedEvent(event *larkim.P2ChatDisbandedV1) bool {
	return event != nil && event.EventV2Base != nil && event.EventV2Base.Header != nil && event.Event != nil && event.Event.ChatId != nil
}
