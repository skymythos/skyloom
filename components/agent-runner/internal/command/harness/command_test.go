package harness

import (
	"bytes"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestHelpDoesNotStartRuntime(t *testing.T) {
	t.Setenv("FUSION_DEVELOPMENT_USER_ID", "")
	t.Setenv("FUSION_EXECUTION_ENGINE", "invalid")
	for _, args := range [][]string{
		{"--help"}, {"sandbox", "--help"}, {"development-environment", "--help"},
		{"render", "--help"},
		{"sandbox", "project-memory-migrate", "--help"},
		{"desktop", "--help"}, {"desktop", "serve", "--help"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			root := NewCommand()
			var out bytes.Buffer
			root.SetOut(&out)
			root.SetErr(&out)
			root.SetArgs(args)
			if err := root.Execute(); err != nil || !strings.Contains(out.String(), "Usage:") {
				t.Fatalf("help: %v, %s", err, out.String())
			}
		})
	}
}

func TestInvalidInvocationDoesNotMutateArgv(t *testing.T) {
	before := append([]string(nil), os.Args...)
	for _, args := range [][]string{{"unknown"}, {"sandbox", "unexpected"}, {"sandbox", "--not-a-flag"}, {"git-proxy-connect", "host"}} {
		if err := Execute("fusion-harness", args); err == nil || ExitCode(err) != 2 {
			t.Fatalf("%v: %v", args, err)
		}
	}
	if !reflect.DeepEqual(before, os.Args) {
		t.Fatal("mutated global argv")
	}
}

func TestExecutableAliases(t *testing.T) {
	args := []string{"--help"}
	got := commandArguments("/app/fusion-development-environment", args)
	if !reflect.DeepEqual(got, []string{"sandbox", "--help"}) || !reflect.DeepEqual(args, []string{"--help"}) {
		t.Fatalf("fusion-development-environment: %v", got)
	}
}
