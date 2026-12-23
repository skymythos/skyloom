package application

import (
	"strings"
	"testing"
)

func TestSandboxProviderSelectionAllowsE2BAndTransitionalAgentSandboxDevelopment(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name        string
		opts        Options
		task        string
		development string
	}{
		{"defaults", Options{}, "e2b", "agent-sandbox"},
		{"explicit-e2b", Options{TaskSandboxProvider: " e2b "}, "e2b", "agent-sandbox"},
		{"e2b-task-with-builtin-development", Options{TaskSandboxProvider: "e2b", DevelopmentSandboxProvider: "agent-sandbox"}, "e2b", "agent-sandbox"},
		{"e2b-unified-development", Options{TaskSandboxProvider: "e2b", DevelopmentSandboxProvider: "e2b"}, "e2b", "e2b"},
	} {
		t.Run(test.name, func(t *testing.T) {
			task, development, err := resolveSandboxProviderModes(test.opts)
			if err != nil || task != test.task || development != test.development {
				t.Fatalf("modes = %q, %q, %v", task, development, err)
			}
		})
	}
}

func TestRetiredSandboxProvidersFailBeforeStartup(t *testing.T) {
	for _, opts := range []Options{
		{TaskSandboxProvider: "agent-sandbox"},
		{TaskSandboxProvider: "kubernetes"},
		{TaskSandboxProvider: "external"},
	} {
		for name, entry := range map[string]func(Options) error{"serve": Serve, "upgrade": UpgradeDevelopmentEnvironment} {
			err := entry(opts)
			if err == nil || !strings.Contains(err.Error(), "retired") || !strings.Contains(err.Error(), "=e2b") {
				t.Fatalf("%s (%+v): retired task configuration did not return e2b migration guidance: %v", name, opts, err)
			}
		}
	}
	for name, entry := range map[string]func(Options) error{"serve": Serve, "upgrade": UpgradeDevelopmentEnvironment} {
		err := entry(Options{DevelopmentSandboxProvider: "kubernetes"})
		if err == nil || !strings.Contains(err.Error(), "CRD/controller") || !strings.Contains(err.Error(), "=agent-sandbox") {
			t.Fatalf("%s: retired development configuration did not return migration guidance before startup: %v", name, err)
		}
	}
	for _, opts := range []Options{
		{DevelopmentSandboxProvider: "external"},
		{TaskSandboxProvider: "unknown"},
		{DevelopmentSandboxProvider: "unknown"},
	} {
		if err := opts.ValidateSandboxProviders(); err == nil {
			t.Fatalf("unsupported provider accepted: %#v", opts)
		}
	}
}
