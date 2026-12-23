package enterpriseconnector

import (
	"errors"
	"strings"
	"testing"
)

func TestIMApplicationClaimedErrorWrapsAndFormats(t *testing.T) {
	err := &IMApplicationClaimedError{
		AppID:      "cli_abc",
		HolderKind: "managed_agent",
		HolderName: "财务助手",
		HolderID:   "agent-1",
	}
	if !errors.Is(err, ErrIMApplicationClaimed) {
		t.Fatalf("expected errors.Is(ErrIMApplicationClaimed), got %v", err)
	}
	if !strings.Contains(err.Error(), "财务助手") {
		t.Fatalf("expected holder name in error, got %q", err.Error())
	}
	if got := normalizeIMProviderFamily("feishu"); got != "lark" {
		t.Fatalf("normalizeIMProviderFamily(feishu) = %q, want lark", got)
	}
}
