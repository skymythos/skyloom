package idehost

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommandHelpAndInvalidArgumentsHaveNoRuntimeSideEffects(t *testing.T) {
	for _, test := range []struct {
		name      string
		args      []string
		wantError bool
	}{
		{name: "help", args: []string{"--help"}},
		{name: "unknown flag", args: []string{"--unknown"}, wantError: true},
		{name: "positional argument", args: []string{"extra"}, wantError: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			runtimeRoot := filepath.Join(t.TempDir(), "ide")
			command := NewCommand()
			var output bytes.Buffer
			command.SetOut(&output)
			command.SetErr(&output)
			command.SetArgs(append(test.args, "--runtime-root="+runtimeRoot))
			err := command.Execute()
			if test.wantError {
				var coded interface{ ExitCode() int }
				if !errors.As(err, &coded) || coded.ExitCode() != 2 {
					t.Fatalf("invalid arguments error = %v; want exit code 2", err)
				}
			} else if err != nil || !strings.Contains(output.String(), "--idle-ttl") {
				t.Fatalf("help = %q, %v", output.String(), err)
			}
			if _, err := os.Stat(runtimeRoot); !os.IsNotExist(err) {
				t.Fatalf("runtime directory was created: %v", err)
			}
		})
	}
}
