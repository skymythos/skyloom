package command

import (
	"bytes"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/application"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
)

func TestStartupLoadsMCPPolicyFromEnvironment(t *testing.T) {
	for name, tc := range map[string]struct {
		value     string
		set       bool
		plaintext bool
	}{
		"unset allows plaintext": {set: false, plaintext: true},
		"false turns it off":     {value: "false", set: true, plaintext: false},
		"true allows it":         {value: "true", set: true, plaintext: true},
	} {
		if tc.set {
			t.Setenv(mcpendpoint.EnvAllowPlaintext, tc.value)
		} else {
			t.Setenv(mcpendpoint.EnvAllowPlaintext, "")
		}
		var got application.Options
		if err := Execute(nil, serveOnly(func(opts application.Options) error { got = opts; return nil }), &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got.MCPPolicy.AllowPlaintext != tc.plaintext {
			t.Fatalf("%s: policy=%+v", name, got.MCPPolicy)
		}
	}
}

func TestInvalidMCPPolicyValueStopsStartup(t *testing.T) {
	t.Setenv(mcpendpoint.EnvAllowPlaintext, "maybe")
	called := false
	err := Execute(nil, serveOnly(func(application.Options) error { called = true; return nil }), &bytes.Buffer{}, &bytes.Buffer{})
	if err == nil || called {
		t.Fatalf("err=%v called=%v", err, called)
	}
}
