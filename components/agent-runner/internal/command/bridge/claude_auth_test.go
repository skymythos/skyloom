package bridge

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClaudeAuthProbeDoesNotAcquireSessionOwner(t *testing.T) {
	directory := t.TempDir()
	native := filepath.Join(directory, "claude")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\"\nprintf 'native diagnostic\\n' >&2\nexit 7\n"
	if err := os.WriteFile(native, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FUSION_CLAUDE_OWNER_SOCKET", filepath.Join(t.TempDir(), "busy-owner.sock"))
	t.Setenv("PATH", directory)
	var output, errorOutput bytes.Buffer
	code := Execute(t.Context(), []string{"auth", "status", "--json"}, bytes.NewReader(nil), &output, &errorOutput)
	if code != 7 || output.String() != "auth status --json\n" || errorOutput.String() != "native diagnostic\n" {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, output.String(), errorOutput.String())
	}
}

func TestClaudeAuthProbeReportsNativeLaunchFailure(t *testing.T) {
	t.Setenv("FUSION_CLAUDE_OWNER_SOCKET", filepath.Join(t.TempDir(), "owner.sock"))
	t.Setenv("PATH", t.TempDir())
	var output, errorOutput bytes.Buffer
	code := Execute(t.Context(), []string{"auth", "status", "--json"}, bytes.NewReader(nil), &output, &errorOutput)
	if code != 1 || !strings.Contains(errorOutput.String(), "run native Claude auth status") || output.Len() != 0 {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, output.String(), errorOutput.String())
	}
}

func TestClaudeAuthProbeHonorsCanceledContext(t *testing.T) {
	t.Setenv("FUSION_CLAUDE_OWNER_SOCKET", filepath.Join(t.TempDir(), "owner.sock"))
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "claude"), []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", directory)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var output, errorOutput bytes.Buffer
	code := Execute(ctx, []string{"auth", "status", "--json"}, bytes.NewReader(nil), &output, &errorOutput)
	if code != 1 || !strings.Contains(errorOutput.String(), "context canceled") || output.Len() != 0 {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, output.String(), errorOutput.String())
	}
}

func TestClaudeAuthProbeUsesInstalledNativeDefault(t *testing.T) {
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "claude"), []byte("#!/bin/sh\nprintf 'native auth status\\n'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", directory)
	t.Setenv("FUSION_CLAUDE_OWNER_SOCKET", filepath.Join(directory, "owner.sock"))
	var output, errorOutput bytes.Buffer
	code := Execute(t.Context(), []string{"auth", "status", "--json"}, bytes.NewReader(nil), &output, &errorOutput)
	if code != 0 || output.String() != "native auth status\n" || errorOutput.Len() != 0 {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, output.String(), errorOutput.String())
	}
}

func TestClaudeAuthProbeDoesNotMatchOtherCommands(t *testing.T) {
	for _, arguments := range [][]string{{"auth", "logout"}, {"auth", "status"}, {"auth", "status", "--json", "--token=private"}} {
		t.Run(strings.Join(arguments, " "), func(t *testing.T) {
			t.Setenv("FUSION_CLAUDE_OWNER_SOCKET", filepath.Join(t.TempDir(), "missing.sock"))
			var output, errorOutput bytes.Buffer
			code := Execute(t.Context(), arguments, bytes.NewReader(nil), &output, &errorOutput)
			if code != 1 || !strings.Contains(errorOutput.String(), "attach Claude Agent gateway") || strings.Contains(errorOutput.String(), "private") {
				t.Fatalf("code=%d stderr=%q", code, errorOutput.String())
			}
		})
	}
}
