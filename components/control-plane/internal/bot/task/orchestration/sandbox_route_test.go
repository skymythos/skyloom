package remotetask

import (
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestResolveSandboxRouteUsesLiveProviderWebEndpointAndScopedBearer(t *testing.T) {
	access := sandbox.RunnerAccess{Mode: sandbox.RunnerAccessDirect, Endpoint: "http://10.244.2.37:8081", WebEndpoint: "http://10.244.2.37:8082", Generation: 1}
	provider := &fakeProvider{runnerAccess: access}
	handle := sandbox.Handle{ID: "agentsandbox:fusion/task", TaskID: "sandbox-1", RunnerAccess: access, Endpoint: access.Endpoint}
	manager := &Manager{
		provider: provider,
		tokenKey: []byte("0123456789abcdef0123456789abcdef"),
		records:  map[string]persistedRecord{"task-1": {TaskID: "task-1", WorkspaceID: "workspace-1", SandboxID: "sandbox-1", RuntimeGeneration: 3}},
		routes:   map[string]*route{"task-1": {workspaceID: "workspace-1", sandbox: handle}},
	}
	resolved, err := manager.ResolveSandboxRoute(t.Context(), "workspace-1", "task-1", 3)
	if err != nil {
		t.Fatal(err)
	}
	if resolved.Upstream != "http://10.244.2.37:8082/" || resolved.UpstreamBearer != manager.sandboxGatewayToken("sandbox-1") || resolved.UpstreamBearer == manager.runnerToken("sandbox-1") {
		t.Fatalf("resolved = %#v", resolved)
	}
	if _, err = manager.ResolveSandboxRoute(t.Context(), "workspace-1", "task-1", 2); err == nil {
		t.Fatal("stale runtime generation must fail closed")
	}
}

func TestResolveSandboxRouteAcceptsRouteSpecificProviderRelayWebEndpoint(t *testing.T) {
	access := sandbox.RunnerAccess{Mode: sandbox.RunnerAccessRelay, Endpoint: "https://provider-relay.example", WebEndpoint: "https://provider-relay.example/web/opaque-route/", RouteID: "opaque-route", Generation: 5}
	provider := &fakeProvider{runnerAccess: access}
	handle := sandbox.Handle{ID: "remote:provider-a/sandbox-1", TaskID: "sandbox-1", RunnerAccess: access, Endpoint: access.Endpoint}
	manager := &Manager{
		provider: provider,
		tokenKey: []byte("0123456789abcdef0123456789abcdef"),
		records:  map[string]persistedRecord{"task-1": {TaskID: "task-1", WorkspaceID: "workspace-1", SandboxID: "sandbox-1", RuntimeGeneration: 5}},
		routes:   map[string]*route{"task-1": {workspaceID: "workspace-1", sandbox: handle}},
	}
	resolved, err := manager.ResolveSandboxRoute(t.Context(), "workspace-1", "task-1", 5)
	if err != nil {
		t.Fatal(err)
	}
	if resolved.Upstream != access.WebEndpoint || resolved.UpstreamBearer != manager.sandboxGatewayToken("sandbox-1") {
		t.Fatalf("resolved provider web relay = %#v", resolved)
	}
}
