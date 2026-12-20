package acpdriver

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	dagrun "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
	model "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/model"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

func TestStageEnvironmentResolvesLiteralAndRequiredReference(t *testing.T) {
	vars := []executionmanifest.EnvironmentVariable{{Name: "REGION", Value: "ap-southeast-1"}, {Name: "TOKEN", ValueFromSystemEnv: "TASK_TOKEN"}, {Name: "EMPTY"}}
	lookup := func(name string) (string, bool) { return "secret-value", name == "TASK_TOKEN" }
	got, err := resolveStageEnvironment(vars, lookup)
	if err != nil || !reflect.DeepEqual(got, []string{"REGION=ap-southeast-1", "TOKEN=secret-value", "EMPTY="}) {
		t.Fatalf("environment resolution failed: %v", err)
	}
	if vars[1].Value != "" {
		t.Fatal("secret was written back into frozen manifest")
	}
	if _, err = resolveStageEnvironment(vars, func(string) (string, bool) { return "", false }); err == nil {
		t.Fatal("missing reference accepted")
	}
	if _, err = resolveStageEnvironment(append(vars, vars[0]), lookup); err == nil {
		t.Fatal("duplicate accepted")
	}
}

func TestLocalCLIStageCannotOverrideNativeConfigurationBeforeProcessStart(t *testing.T) {
	for _, name := range []string{"HOME", "CODEX_HOME", "CODEX_PATH", "ANTHROPIC_BASE_URL", "ANTHROPIC_API_KEY", "FUSION_PI_EXECUTABLE", "FUSION_PI_CONFIG_SOURCE", "FUSION_PI_MODEL"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			marker := filepath.Join(root, "started")
			selection := &executionmanifest.LocalCLISelection{MachineID: "machine", ProfileID: "profile", ProfileRevision: "frozen", RuntimeID: "codex"}
			driver, err := New(Config{Model: model.Resolved{Source: executionmanifest.ModelSourceLocalCLI, LocalCLI: selection}, Adapters: map[string]Adapter{"codex": {RuntimeID: "codex", Version: "test", Command: []string{"/bin/sh", "-c", "touch \"$1\"", "fixture", marker}}}})
			if err != nil {
				t.Fatal(err)
			}
			request := dagrun.StageRequest{TaskID: "task", Attempt: 1, AttemptDir: filepath.Join(root, "attempt"), WorkDir: root, OutputDir: root, Stage: dagrun.Stage{ID: "work", AgentRuntime: dagrun.AgentRuntimeSelection{RuntimeID: "codex", AdapterVersion: "test", ProtocolVersion: 1}, Environment: []executionmanifest.EnvironmentVariable{{Name: name, Value: "remote-override"}}}, Model: dagrun.ModelSelection{Source: executionmanifest.ModelSourceLocalCLI, LocalCLI: selection}}
			if err := driver.Execute(context.Background(), request); err == nil || !strings.Contains(err.Error(), name) {
				t.Fatalf("unexpected rejection: %v", err)
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatalf("native process started before validating local identity: %v", err)
			}
		})
	}
}

func TestDriverRetainsFrozenLocalCLIIdentityAfterCallerMutation(t *testing.T) {
	selection := &executionmanifest.LocalCLISelection{MachineID: "machine", ProfileID: "profile", ProfileRevision: "frozen", RuntimeID: "codex"}
	driver, err := New(Config{Model: model.Resolved{Source: executionmanifest.ModelSourceLocalCLI, LocalCLI: selection}, Adapters: map[string]Adapter{"codex": {RuntimeID: "codex", Version: "test", Command: []string{"not-started"}}}})
	if err != nil {
		t.Fatal(err)
	}
	frozen := *selection
	selection.ProfileRevision = "caller-mutated"
	request := dagrun.StageRequest{Stage: dagrun.Stage{ID: "work", AgentRuntime: dagrun.AgentRuntimeSelection{RuntimeID: "codex"}}, Model: dagrun.ModelSelection{Source: executionmanifest.ModelSourceLocalCLI, LocalCLI: &frozen}}
	if err := enforceModelLock(request, driver.config.Model); err != nil {
		t.Fatalf("caller mutation changed retained driver identity: %v", err)
	}
}

func TestPiEnvironmentPreservesFrozenConfigurationSource(t *testing.T) {
	for _, source := range []string{"platform", "local_cli"} {
		t.Run(source, func(t *testing.T) {
			d := &Driver{config: Config{Model: model.Resolved{Source: source, ModelID: "selected", Secret: "platform-key"}, NativeCommands: map[string]string{"pi": "/frozen/bin/pi"}}}
			env := strings.Join(d.environment("pi"), "\n")
			for _, expected := range []string{"FUSION_PI_CONFIG_SOURCE=" + source, "FUSION_PI_EXECUTABLE=/frozen/bin/pi", "FUSION_PI_MODEL=selected"} {
				if !strings.Contains(env, expected) {
					t.Fatalf("missing frozen identity %s", expected)
				}
			}
			if source == "local_cli" && strings.Contains(env, "platform-key") {
				t.Fatal("injected platform credential into local CLI")
			}
		})
	}
}
