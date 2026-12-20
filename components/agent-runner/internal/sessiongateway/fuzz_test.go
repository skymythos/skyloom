package sessiongateway

import (
	"path/filepath"
	"strings"
	"testing"
)

func FuzzClaudeSafeArgumentsAndOutputParse(f *testing.F) {
	f.Add("--model", "claude-sonnet-4-5", "--permission-mode", "plan", `{"type":"assistant","message":"ok"}`, "/tmp")
	f.Add("--permission-mode=acceptEdits", "--dangerously-skip-permissions", "hello\x00world", "--", "plain", "/")
	f.Add("", "", "", "", "not-json", ".")

	f.Fuzz(func(t *testing.T, arg1, arg2, arg3, arg4, line, dir string) {
		args := []string{arg1, arg2, arg3, arg4}
		safe := safeArguments(args)
		for _, a := range args {
			if strings.ContainsRune(a, 0) && safe {
				t.Fatalf("safeArguments accepted NUL byte in %q", a)
			}
		}

		full := fullAccessClaudeArguments(args)
		if len(full) == 0 || full[len(full)-1] != "--dangerously-skip-permissions" {
			t.Fatalf("fullAccessClaudeArguments missing authoritative flag: %v", full)
		}
		for _, a := range full[:len(full)-1] {
			if a == "--permission-mode" || strings.HasPrefix(a, "--permission-mode=") || a == "--allow-dangerously-skip-permissions" {
				t.Fatalf("fullAccessClaudeArguments retained forbidden permission flag %q", a)
			}
		}

		if dir != "" && filepath.IsAbs(dir) {
			_ = sameDirectory(dir, filepath.Clean(dir))
		} else if sameDirectory(dir, "/tmp") {
			t.Fatalf("sameDirectory accepted non-abs path %q", dir)
		}

		endpoint := &claudeEndpoint{}
		endpoint.rememberOwnerInput([]byte(line))
		_ = endpoint.rememberClaudeOutput([]byte(line))
	})
}
