package diagnostics

import (
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/identity"
)

func TestBusinessTargetMapsToAuthorizedWorkload(t *testing.T) {
	cases := []struct {
		name     string
		identity sandboxidentity.Identity
		target   sandboxdiagnostic.Target
		allowed  bool
	}{
		{name: "project in development environment", identity: sandboxidentity.Identity{Kind: "development", ID: "environment-1", Generation: 3},
			target: sandboxdiagnostic.Target{Kind: "project", ID: "project-1", Generation: 3}, allowed: true},
		{name: "conversation in development environment", identity: sandboxidentity.Identity{Kind: "development", ID: "environment-1", Generation: 3},
			target: sandboxdiagnostic.Target{Kind: "development", ID: "conversation-1", Generation: 3}, allowed: true},
		{name: "old project runtime", identity: sandboxidentity.Identity{Kind: "development", ID: "environment-1", Generation: 4},
			target: sandboxdiagnostic.Target{Kind: "project", ID: "project-1", Generation: 3}},
		{name: "task cannot use development workload", identity: sandboxidentity.Identity{Kind: "development", ID: "environment-1", Generation: 3},
			target: sandboxdiagnostic.Target{Kind: "task", ID: "task-1", Generation: 3}},
		{name: "task exact identity", identity: sandboxidentity.Identity{Kind: "task", ID: "task-1", Generation: 3},
			target: sandboxdiagnostic.Target{Kind: "task", ID: "task-1", Generation: 3}, allowed: true},
		{name: "different task", identity: sandboxidentity.Identity{Kind: "task", ID: "task-2", Generation: 3},
			target: sandboxdiagnostic.Target{Kind: "task", ID: "task-1", Generation: 3}},
		{name: "automation exact identity", identity: sandboxidentity.Identity{Kind: "automation", ID: "run-1", Generation: 3},
			target: sandboxdiagnostic.Target{Kind: "automation", ID: "run-1", Generation: 3}, allowed: true},
		{name: "different automation", identity: sandboxidentity.Identity{Kind: "automation", ID: "run-2", Generation: 3},
			target: sandboxdiagnostic.Target{Kind: "automation", ID: "run-1", Generation: 3}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := validateEndpoint(Endpoint{ManagementURL: "http://127.0.0.1", Identity: tc.identity}, tc.target)
			if (err == nil) != tc.allowed {
				t.Fatalf("allowed=%v err=%v", tc.allowed, err)
			}
		})
	}
}
