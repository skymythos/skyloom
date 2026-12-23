package workspaceedit

import (
	"encoding/json"
	"testing"
)

// 普通 IDE 命令省略 grant/fence；旧客户端提供这些字段时仍能解码。
func TestFileEditRequestAllowsOptionalLegacyControl(t *testing.T) {
	for _, legacy := range []string{"", `,"grantId":"old-grant","fence":42`} {
		payload := `{"workspaceId":"w","conversationId":"c","scope":"project","action":"write","path":"file","clientId":"tab","requestId":"request","generation":2,"sourceFence":"source"` + legacy + `}`
		var value FileEditRequest
		if err := json.Unmarshal([]byte(payload), &value); err != nil {
			t.Fatal(err)
		}
		if value.Generation != 2 || value.SourceFence != "source" {
			t.Fatalf("source metadata lost: %#v", value)
		}
		if legacy != "" && (value.GrantID != "old-grant" || value.Fence != 42) {
			t.Fatalf("legacy control fields lost: %#v", value)
		}
	}
	raw, err := json.Marshal(FileEditRequest{RequestID: "request"})
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"grantId", "fence"} {
		if _, exists := fields[field]; exists {
			t.Errorf("zero legacy field %s was not omitted", field)
		}
	}
}
