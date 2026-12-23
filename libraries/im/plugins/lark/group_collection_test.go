package lark

import "testing"

func TestPlatformCollectionAdmitsAllHumansAndRejectsBotEchoes(t *testing.T) {
	adapter := &SDKAdapter{config: SDKConfig{Provider: "lark", TenantID: roleScope}}
	for _, kind := range []string{"user", "app", "bot", "unknown"} {
		spec := humanEvent("group-" + kind)
		spec.chatType = "group"
		spec.senderType = kind
		event, admitted, err := adapter.admitMessage(spec.normalized(t))
		if err != nil || admitted != (kind == "user") {
			t.Fatal(kind, admitted, err)
		}
		if admitted && (event.MentionedBot || event.SenderExternalID == "") {
			t.Fatal("ordinary human lost", event)
		}
	}
}
