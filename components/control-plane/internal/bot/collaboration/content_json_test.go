package collaboration_test

import (
	"encoding/json"
	"strings"
	"testing"

	collaboration "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	contentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
)

func TestMemberContentJSONKeepsExplicitEmpty(t *testing.T) {
	empty, err := json.Marshal(collaboration.Session{LastContent: []contentv1.Part{}})
	if err != nil || !strings.Contains(string(empty), `"lastContent":[]`) {
		t.Fatalf("empty content missing: %s, %v", empty, err)
	}
	var restored collaboration.Session
	if json.Unmarshal(empty, &restored) != nil || restored.LastContent == nil || len(restored.LastContent) != 0 {
		t.Fatalf("empty member content lost: %#v", restored.LastContent)
	}
	unloaded, err := json.Marshal(collaboration.Session{})
	if err != nil || strings.Contains(string(unloaded), `"lastContent":`) {
		t.Fatalf("unloaded content advertised: %s, %v", unloaded, err)
	}
}
