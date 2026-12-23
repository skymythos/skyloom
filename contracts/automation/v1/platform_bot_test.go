package automation

import "testing"

func TestPlatformBotSourceIdentity(t *testing.T) {
	a := PlatformBotConnectorID("org", "lark", "tenant", "app", "https://open.larksuite.com")
	if a != PlatformBotConnectorID("org", "lark", "tenant", "app", "https://open.larksuite.com") || !IsPlatformBotConnector(a) {
		t.Fatal(a)
	}
	for _, b := range []string{PlatformBotConnectorID("org", "lark", "tenant", "app", "https://open.feishu.cn"), PlatformBotConnectorID("other", "lark", "tenant", "app", "https://open.larksuite.com"), PlatformBotConnectorID("org", "lark", "other", "app", "https://open.larksuite.com"), PlatformBotConnectorID("org", "lark", "tenant", "other", "https://open.larksuite.com")} {
		if a == b {
			t.Fatal("different application reused source")
		}
	}
}
