package acpdriver

import (
	"fmt"
	"strings"

	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

// Resolve only the frozen stage's explicit variables. Never mutate the Runner
// environment: concurrent stages may use different values for the same name.
func resolveStageEnvironment(variables []executionmanifest.EnvironmentVariable, lookup func(string) (string, bool)) ([]string, error) {
	result := make([]string, 0, len(variables))
	seen := make(map[string]bool, len(variables))
	for _, variable := range variables {
		if seen[variable.Name] {
			return nil, fmt.Errorf("duplicate stage environment variable %q", variable.Name)
		}
		seen[variable.Name] = true
		value := variable.Value
		if variable.ValueFromSystemEnv != "" {
			var found bool
			value, found = lookup(variable.ValueFromSystemEnv)
			if !found {
				return nil, fmt.Errorf("stage environment variable %q requires missing source %q", variable.Name, variable.ValueFromSystemEnv)
			}
		}
		if variable.Name == "" || strings.ContainsAny(variable.Name, "=\x00") || strings.ContainsRune(value, '\x00') {
			return nil, fmt.Errorf("invalid stage environment variable %q", variable.Name)
		}
		result = append(result, variable.Name+"="+value)
	}
	return result, nil
}
