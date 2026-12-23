package imgateway

const (
	GroupLifecycleDisbanded  = "disbanded"
	GroupLifecycleBotRemoved = "bot_removed"
)

type GroupLifecycleEvent struct {
	Provider, TenantID, ReceiverTenantKey, AppID, ExternalChatID, EventID, Kind string
}

const MessageLifecycleRecalled = "recalled"

type MessageLifecycleEvent struct {
	Provider, TenantID, ReceiverTenantKey, AppID, ExternalChatID, ExternalMessageID, EventID, Kind string
}
