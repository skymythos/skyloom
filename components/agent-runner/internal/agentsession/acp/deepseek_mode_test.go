package acpbot

import (
	"testing"
)

func TestDeepSeekApprovalUsesPermissionChannelAndRejectsPlanning(t *testing.T) {
	runtime := &Session{runtimeID: "deepseek"}
	for _, mode := range []string{"confirm_each", "smart_approval", "automatic"} {
		if err := runtime.SelectActionMode(t.Context(), mode); err != nil {
			t.Fatal(err)
		}
	}
	if err := runtime.SelectWorkMode(t.Context(), "default"); err != nil {
		t.Fatal(err)
	}
	if err := runtime.SelectWorkMode(t.Context(), "plan"); err == nil {
		t.Fatal("unimplemented planning mode accepted")
	}
}
