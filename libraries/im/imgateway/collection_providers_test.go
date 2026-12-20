package imgateway

import "testing"

func TestSharedCollectionAcceptsRegisteredProvidersAndRejectsUnknown(t *testing.T) {
	for _, provider := range []string{"feishu", "lark", "slack", "wecom", "dingtalk"} {
		if !SupportsGroupCollection(provider) {
			t.Fatalf("registered provider %q cannot collect shared discussion", provider)
		}
	}
	for _, provider := range []string{"", "unknown", "Slack", "wecom-webhook"} {
		if SupportsGroupCollection(provider) {
			t.Fatalf("unknown provider %q bypassed collection boundary", provider)
		}
	}
}
