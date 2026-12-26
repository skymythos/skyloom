package imgateway

const (
	GroupLifecycleDisbanded  = "disbanded"
	GroupLifecycleBotAdded   = "bot_added"
	GroupLifecycleBotRemoved = "bot_removed"
)

type GroupLifecycleEvent struct {
	Provider, TenantID, ReceiverTenantKey, AppID, ExternalChatID, ChatName, EventID, Kind string
}

const MessageLifecycleRecalled = "recalled"

type MessageLifecycleEvent struct {
	Provider, TenantID, ReceiverTenantKey, AppID, ExternalChatID, ExternalMessageID, EventID, Kind string
}
