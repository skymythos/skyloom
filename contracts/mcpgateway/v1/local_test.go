package mcpgateway

import (
	"strings"
	"testing"
)

func TestLocalCommandUsesExplicitArgv(t *testing.T) {
	if err := ValidateLocalCommand("/usr/local/bin/npx", []string{"--yes", "@scope/mcp", "path with spaces"}, []string{"TOKEN"}); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{"", "npx --yes", "npx\x00", "npx\n", "npx;echo", "npx|sh", strings.Repeat("x", 4097)} {
		if ValidateLocalCommand(cmd, nil, nil) == nil {
			t.Fatalf("command accepted: %q", cmd)
		}
	}
	for _, args := range [][]string{{"bad\x00"}, {strings.Repeat("x", 8193)}, make([]string, 33)} {
		if ValidateLocalCommand("node", args, nil) == nil {
			t.Fatal("invalid args accepted")
		}
	}
	if ValidateLocalCommand("node", nil, []string{"TOKEN", "TOKEN"}) == nil {
		t.Fatal("duplicate env accepted")
	}
}
