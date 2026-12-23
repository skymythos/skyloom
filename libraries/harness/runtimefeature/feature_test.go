package runtimefeature

import "testing"

func TestModeContractDefaultsAndValidation(t *testing.T) {
	for _, test := range []struct {
		mode  string
		valid bool
		want  string
	}{
		{"", true, ModeHeadless},
		{ModeHeadless, true, ModeHeadless},
		{ModeHeaded, true, ModeHeaded},
		{"tablet", false, "tablet"},
		{"HEADED", false, "HEADED"},
	} {
		if got := ValidMode(test.mode); got != test.valid {
			t.Fatalf("ValidMode(%q) = %v", test.mode, got)
		}
		if got := NormalizeMode(test.mode); got != test.want {
			t.Fatalf("NormalizeMode(%q) = %q", test.mode, got)
		}
	}
}

func TestActionsRemainLimitedToBrowserLifecycle(t *testing.T) {
	for _, action := range []string{"enable", "start", "stop", "uninstall"} {
		if !ValidAction(action) {
			t.Fatalf("ValidAction(%q) rejected lifecycle action", action)
		}
	}
	for _, action := range []string{"", "view", "enable-headless", "start "} {
		if ValidAction(action) {
			t.Fatalf("ValidAction(%q) accepted unknown action", action)
		}
	}
}
