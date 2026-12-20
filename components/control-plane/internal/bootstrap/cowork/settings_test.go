package cowork

import (
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
)

func TestCoworkEnvironmentSettingsReadsMCPPolicy(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		values    map[string]string
		plaintext bool
		fails     bool
	}{
		"default allows plaintext": {values: nil, plaintext: true},
		"switch off":               {values: map[string]string{mcpendpoint.EnvAllowPlaintext: "false"}},
		"typo stops startup":       {values: map[string]string{mcpendpoint.EnvAllowPlaintext: "flase"}, fails: true},
		"artifact config is bad":   {values: map[string]string{"FUSION_AUTOMATION_ARTIFACT_BUCKET": "b"}, fails: true},
	} {
		settings, err := EnvironmentSettings(func(name string) (string, bool) { value, ok := tc.values[name]; return value, ok })
		if (err != nil) != tc.fails || (!tc.fails && settings.MCPPolicy.AllowPlaintext != tc.plaintext) {
			t.Fatalf("%s: settings=%+v err=%v", name, settings, err)
		}
	}
}
