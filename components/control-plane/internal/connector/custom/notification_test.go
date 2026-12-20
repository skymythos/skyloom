package customconnector_test

import (
	customconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/custom"
	"testing"
)

func TestOAuthNotificationOriginsAreExplicitAndExact(t *testing.T) {
	c := customconnector.Connector{NotificationOrigins: []string{"https://api.example"}}
	for target, want := range map[string]bool{"https://api.example/send?x=1": true, "https://API.example:443/send": true, "https://api.example.evil/send": false, "https://api.example:8443/send": false, "http://api.example/send": false, "https://user:secret@api.example/send": false} {
		if got := customconnector.AllowsNotification(c, target); got != want {
			t.Errorf("target %q: got %v want %v", target, got, want)
		}
	}
	for _, origin := range []string{"http://api.example", "https://api.example/path", "https://api.example?token=secret", "https://user:pass@api.example", "https://api.example#fragment"} {
		if customconnector.ValidNotificationOrigins([]string{origin}) {
			t.Errorf("unsafe origin accepted: %q", origin)
		}
	}
	if customconnector.AllowsNotification(customconnector.Connector{}, "https://api.example/send") {
		t.Fatal("empty policy allowed token export")
	}
}
