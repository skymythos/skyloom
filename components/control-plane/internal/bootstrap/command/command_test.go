package command

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/application"
)

func TestHelpAndInvalidArgumentsDoNotStart(t *testing.T) {
	for _, args := range [][]string{
		{"--help"},
		{"-help"},
		{"--unknown=value"},
		{"--development-environment-idle-default-minutes=wrong"},
		{"--sandbox-provider=agent-sandbox"},
		{"-sandbox-provider=agent-sandbox"},
		{"--task-sandbox-provider-protocol=fusion.provider/v1"},
		{"-task-sandbox-provider-protocol=fusion.provider/v1"},
		{"unexpected"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			called := false
			var output bytes.Buffer
			err := Execute(args, serveOnly(func(application.Options) error { called = true; return nil }), &output, &output)
			if args[0] == "--help" || args[0] == "-help" {
				if err != nil || !strings.Contains(output.String(), "--task-sandbox-provider") || strings.Contains(output.String(), "--sandbox-provider ") || strings.Contains(output.String(), "--task-sandbox-provider-protocol") {
					t.Fatalf("help: err=%v output=%q", err, output.String())
				}
			} else if err == nil {
				t.Fatal("expected argument error")
			}
			if called {
				t.Fatal("startup ran before valid argument parsing")
			}
		})
	}
}

func TestDeprecatedKubernetesAndRetiredExternalProvidersDoNotStart(t *testing.T) {
	for _, args := range [][]string{
		{"-task-sandbox-provider=agent-sandbox"},
		{"--task-sandbox-provider=agent-sandbox"},
		{"-task-sandbox-provider=kubernetes"},
		{"--task-sandbox-provider=external"},
	} {
		called := false
		err := Execute(args, serveOnly(func(application.Options) error { called = true; return nil }), &bytes.Buffer{}, &bytes.Buffer{})
		if err == nil || called {
			t.Fatalf("args=%v err=%v startup_called=%v", args, err, called)
		}
	}
}

func TestSingleDashLongFlagsAndIndependentCommands(t *testing.T) {
	for _, tc := range []struct {
		args     []string
		provider string
	}{
		{[]string{"-task-sandbox-provider=e2b", "-planner-candidate-tools"}, "e2b"},
		{[]string{"--task-sandbox-provider=e2b"}, "e2b"},
		{[]string{}, "e2b"},
	} {
		var got application.Options
		if err := Execute(tc.args, serveOnly(func(opts application.Options) error { got = opts; return nil }), &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
			t.Fatal(err)
		}
		if got.TaskSandboxProvider != tc.provider || got.DevelopmentSandboxProvider != "agent-sandbox" {
			t.Fatalf("provider defaults: %+v", got)
		}
		if len(tc.args) > 1 && !got.PlannerCandidateTools {
			t.Fatalf("expected planner candidate tools set: %+v", got)
		}
		if len(tc.args) == 0 && got.PlannerCandidateTools {
			t.Fatalf("new command inherited prior flags: %+v", got)
		}
	}
}

func TestStartupErrorReturnsAfterRuntimeCleanup(t *testing.T) {
	parent := t.TempDir()
	t.Setenv("TMPDIR", parent)
	t.Setenv("FUSION_ENCRYPTION_KEY_FILE", "")
	t.Setenv("FUSION_REQUIREMENT_S3_ENDPOINT", "")
	err := Execute(nil, Entrypoints{Serve: application.Serve, UpgradeDevelopmentEnvironment: application.UpgradeDevelopmentEnvironment}, &bytes.Buffer{}, &bytes.Buffer{})
	var startupErr application.StartupError
	if !errors.As(err, &startupErr) || startupErr.ExitCode() != 1 {
		t.Fatalf("startup error = %v, want code 1", err)
	}
	entries, readErr := os.ReadDir(parent)
	if readErr != nil {
		t.Fatal(readErr)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "fusion-local-") {
			t.Fatalf("temporary runtime directory not cleaned: %s", filepath.Join(parent, entry.Name()))
		}
	}
}

func serveOnly(serve func(application.Options) error) Entrypoints {
	return Entrypoints{Serve: serve}
}

// recordingEntrypoints 记录哪个入口被调用以及收到的参数。
type recordingEntrypoints struct {
	served, upgraded bool
	opts             application.Options
}

func (r *recordingEntrypoints) entrypoints() Entrypoints {
	return Entrypoints{
		Serve:                         func(opts application.Options) error { r.served, r.opts = true, opts; return nil },
		UpgradeDevelopmentEnvironment: func(opts application.Options) error { r.upgraded, r.opts = true, opts; return nil },
	}
}

func TestDevenvUpgradeCallsUpgradeEntrypoint(t *testing.T) {
	for _, tc := range []struct {
		name  string
		args  []string
		stage string
	}{
		{"subcommand default stage", []string{"devenv", "upgrade", "--user", "user-a"}, "plan"},
		{"subcommand with service flags", []string{"--runner-image=runner:test", "devenv", "upgrade", "--user=user-a", "--stage=apply"}, "apply"},
		{"deprecated alias", []string{"--upgrade-development-environment-user=user-a", "--upgrade-development-environment-stage=stop"}, "stop"},
		{"deprecated single-dash alias", []string{"-upgrade-development-environment-user", "user-a", "-upgrade-development-environment-stage", "start"}, "start"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var record recordingEntrypoints
			var stderr bytes.Buffer
			if err := Execute(tc.args, record.entrypoints(), &bytes.Buffer{}, &stderr); err != nil {
				t.Fatalf("execute: %v", err)
			}
			if record.served || !record.upgraded {
				t.Fatalf("served=%v upgraded=%v, want upgrade only", record.served, record.upgraded)
			}
			if record.opts.UpgradeDevelopmentEnvironmentUser != "user-a" || record.opts.UpgradeDevelopmentEnvironmentStage != tc.stage {
				t.Fatalf("opts user=%q stage=%q", record.opts.UpgradeDevelopmentEnvironmentUser, record.opts.UpgradeDevelopmentEnvironmentStage)
			}
			if record.opts.TaskSandboxProvider != "e2b" {
				t.Fatalf("upgrade did not receive prepared service options: %+v", record.opts)
			}
		})
	}
}

func TestDevenvUpgradeKeepsServiceFlagValues(t *testing.T) {
	var record recordingEntrypoints
	if err := Execute([]string{"devenv", "upgrade", "--user=user-a", "--runner-image=runner:test"}, record.entrypoints(), &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if record.opts.RunnerImage != "runner:test" || record.opts.Address != "127.0.0.1:8080" {
		t.Fatalf("service flags: runner=%q address=%q", record.opts.RunnerImage, record.opts.Address)
	}
}

func TestDevenvUpgradeRejectsInvalidInvocations(t *testing.T) {
	for _, args := range [][]string{
		{"devenv", "upgrade"},
		{"devenv", "upgrade", "--user", "  "},
		{"devenv", "upgrade", "--user=user-a", "extra"},
		{"devenv", "upgrade", "--user=user-a", "--task-sandbox-provider=kubernetes"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var record recordingEntrypoints
			if err := Execute(args, record.entrypoints(), &bytes.Buffer{}, &bytes.Buffer{}); err == nil {
				t.Fatal("expected an error")
			}
			if record.served || record.upgraded {
				t.Fatalf("served=%v upgraded=%v, want no entrypoint", record.served, record.upgraded)
			}
		})
	}
}

func TestRootWithoutUpgradeUserServes(t *testing.T) {
	var record recordingEntrypoints
	if err := Execute([]string{"--upgrade-development-environment-stage=apply"}, record.entrypoints(), &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if !record.served || record.upgraded {
		t.Fatalf("served=%v upgraded=%v, want serve only", record.served, record.upgraded)
	}
}

func TestDeprecatedUpgradeFlagsAreHiddenFromHelp(t *testing.T) {
	var output bytes.Buffer
	var record recordingEntrypoints
	if err := Execute([]string{"--help"}, record.entrypoints(), &output, &output); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output.String(), "upgrade-development-environment") || !strings.Contains(output.String(), "devenv") {
		t.Fatalf("help output: %q", output.String())
	}
}
