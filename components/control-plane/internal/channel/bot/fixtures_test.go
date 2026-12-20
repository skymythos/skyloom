package botchannel

func testEvent(id, chatID, senderID string) Event {
	return Event{Provider: "lark", TenantID: "tenant-1", ChatID: chatID, EventID: id, MessageID: id + "-message", SenderID: senderID, Text: "hello"}
}
