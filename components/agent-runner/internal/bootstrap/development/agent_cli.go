package development

import (
	"fmt"
	"sort"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentcli"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/systemskills"
)

func materializeAgentCLIFromEnvironment(home string, lookup func(string) (string, bool), setenv func(string, string) error) error {
	raw, present := lookup(agentcli.PlanEnvironment)
	if !present || strings.TrimSpace(raw) == "" {
		return systemskills.PrepareHome(home)
	}
	plan, err := agentcli.ParsePlan([]byte(raw))
	if err != nil {
		return fmt.Errorf("parse Development Environment Agent CLI plan: %w", err)
	}
	if err := systemskills.PrepareHome(home); err != nil {
		return err
	}
	environment, err := agentcli.Materialize(home, plan, agentcli.DefaultRegistry())
	if err != nil {
		return fmt.Errorf("materialize Development Environment Agent CLI configuration: %w", err)
	}
	names := make([]string, 0, len(environment))
	for name := range environment {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if err := setenv(name, environment[name]); err != nil {
			return fmt.Errorf("export Development Environment Agent CLI environment %q: %w", name, err)
		}
	}
	return nil
}

// materializeArtifactConfigurationFromEnvironment consumes the one-time
// bootstrap secret before any terminal or Agent CLI session is accepted. The
// value is deliberately removed from process environment before JSON parsing
// or writing private native CLI files.
func materializeArtifactConfigurationFromEnvironment(home string, lookup func(string) (string, bool), unsetenv func(string) error) error {
	raw, present := lookup(artifactruntime.SecretEnvironment)
	if !present || strings.TrimSpace(raw) == "" {
		return nil
	}
	if err := unsetenv(artifactruntime.SecretEnvironment); err != nil {
		return fmt.Errorf("unset artifact configuration runtime secret: %w", err)
	}
	payload, err := artifactruntime.Decode([]byte(raw))
	clearString(&raw)
	if err != nil {
		return fmt.Errorf("decode artifact configuration runtime payload: %w", err)
	}
	environment := map[string]string{}
	for _, name := range []string{"CODEX_HOME", "CLAUDE_CONFIG_DIR", "QWEN_HOME"} {
		if value, ok := lookup(name); ok {
			environment[name] = value
		}
	}
	if err := agentcli.MaterializeArtifactConfiguration(home, payload, environment); err != nil {
		return fmt.Errorf("materialize artifact configuration for native Agent CLIs: %w", err)
	}
	return nil
}

func clearString(value *string) {
	if value == nil || *value == "" {
		return
	}
	bytes := []byte(*value)
	for index := range bytes {
		bytes[index] = 0
	}
	*value = ""
}
