package remotetask

import (
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestResolveRunnerAccessWrapsBuiltinDirectObservationInGatewayRelay(t *testing.T) {
	manager := &Manager{runnerRelayEndpoint: "http://fusion-sandbox-gateway.fusion.svc:8084"}
	handle := sandbox.Handle{TaskID: "sandbox-42"}
	direct := sandbox.RunnerAccess{Mode: sandbox.RunnerAccessDirect, Endpoint: "http://10.244.2.37:8081", Generation: 1}

	access, err := manager.resolveRunnerAccess(t.Context(), handle, direct, direct.Endpoint)
	if err != nil {
		t.Fatal(err)
	}
	if access.Mode != sandbox.RunnerAccessRelay || access.Endpoint != manager.runnerRelayEndpoint || access.RouteID != handle.TaskID || access.Generation != 1 {
		t.Fatalf("relay access = %#v", access)
	}
}

func TestResolveRunnerAccessWrapsProviderRelayInGatewayRelay(t *testing.T) {
	manager := &Manager{runnerRelayEndpoint: "http://fusion-sandbox-gateway.fusion.svc:8084"}
	handle := sandbox.Handle{TaskID: "sandbox-42"}
	providerRelay := sandbox.RunnerAccess{Mode: sandbox.RunnerAccessRelay, Endpoint: "https://provider-relay.example", WebEndpoint: "https://provider-relay.example/web/route-42/", RouteID: "route-42", Generation: 3}

	access, err := manager.resolveRunnerAccess(t.Context(), handle, providerRelay, "")
	if err != nil {
		t.Fatal(err)
	}
	if access.Mode != sandbox.RunnerAccessRelay || access.Endpoint != manager.runnerRelayEndpoint || access.RouteID != handle.TaskID || access.Generation != providerRelay.Generation {
		t.Fatalf("nested relay access = %#v", access)
	}
}

func TestResolveRunnerAccessPreservesValidatedInProcessRunner(t *testing.T) {
	handle := sandbox.Handle{TaskID: "sandbox-42", ProviderID: "managed"}
	direct := sandbox.RunnerAccess{Mode: sandbox.RunnerAccessDirect, Endpoint: "https://runner.internal/instance-42", Generation: 2}
	manager := &Manager{
		runnerRelayEndpoint: "http://fusion-sandbox-gateway.fusion.svc:8084",
		usesInProcessRunner: func(h sandbox.Handle, a sandbox.RunnerAccess) bool {
			return h.ProviderID == handle.ProviderID && a == direct
		},
	}
	access, err := manager.resolveRunnerAccess(t.Context(), handle, direct, "")
	if err != nil || access != direct {
		t.Fatalf("in-process runner access = %#v, err = %v", access, err)
	}
}

func TestResolveRunnerControlRouteUsesLiveProviderObservation(t *testing.T) {
	direct := sandbox.RunnerAccess{Mode: sandbox.RunnerAccessDirect, Endpoint: "http://10.244.2.37:8081", Generation: 1}
	handle := sandbox.Handle{ID: "agentsandbox:fusion/sandbox-42", TaskID: "sandbox-42", RunnerAccess: direct}
	manager := &Manager{
		provider: &fakeProvider{runnerAccess: direct},
		tokenKey: []byte("0123456789abcdef0123456789abcdef"),
		records: map[string]persistedRecord{"task-42": {
			TaskID: "task-42", SandboxID: "sandbox-42", Sandbox: handle, RuntimeGeneration: 3,
		}},
	}
	route, err := manager.ResolveRunnerControlRoute(t.Context(), "sandbox-42")
	if err != nil {
		t.Fatal(err)
	}
	if route.Upstream != direct.Endpoint || route.UpstreamBearer != manager.runnerToken("sandbox-42") || route.RuntimeGeneration != 3 {
		t.Fatalf("route = %#v", route)
	}
}

func TestResolveRunnerControlRoutePreservesProviderRelayRoute(t *testing.T) {
	providerRelay := sandbox.RunnerAccess{Mode: sandbox.RunnerAccessRelay, Endpoint: "https://provider-relay.example", WebEndpoint: "https://provider-relay.example/web/route-42/", RouteID: "route-42", Generation: 4}
	handle := sandbox.Handle{ID: "remote:provider-a/sandbox-42", TaskID: "sandbox-42", RunnerAccess: providerRelay}
	manager := &Manager{
		provider: &fakeProvider{runnerAccess: providerRelay},
		tokenKey: []byte("0123456789abcdef0123456789abcdef"),
		records: map[string]persistedRecord{"task-42": {
			TaskID: "task-42", SandboxID: "sandbox-42", Sandbox: handle, RuntimeGeneration: 4,
		}},
	}
	route, err := manager.ResolveRunnerControlRoute(t.Context(), "sandbox-42")
	if err != nil {
		t.Fatal(err)
	}
	if route.Upstream != providerRelay.Endpoint || route.UpstreamRouteID != providerRelay.RouteID || route.UpstreamBearer != manager.runnerToken("sandbox-42") || route.RuntimeGeneration != 4 {
		t.Fatalf("provider relay route = %#v", route)
	}
}

func TestResolveRunnerControlRouteScopesPreparingRestore(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*persistedRecord)
		denied bool
	}{
		{"preparing", func(*persistedRecord) {}, false},
		{"legacy generation", func(r *persistedRecord) { r.RuntimeGeneration = 0; r.Restore.TargetRuntimeGeneration = 2 }, false},
		{"failed", func(r *persistedRecord) { r.Restore.State = RestoreFailed }, true},
		{"stale generation", func(r *persistedRecord) { r.Restore.TargetRuntimeGeneration = 3 }, true},
		{"live original", func(r *persistedRecord) { r.SandboxDeleted = false }, true},
		{"missing provider identity", func(r *persistedRecord) { r.Restore.NewSandbox.ID = "" }, true},
		{"lost", func(r *persistedRecord) { r.Lost = true }, true},
		{"reused old identity", func(r *persistedRecord) { r.SandboxID = "sandbox-new" }, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			access := sandbox.RunnerAccess{Mode: sandbox.RunnerAccessDirect, Endpoint: "http://10.244.2.37:8081", Generation: 1}
			handle := sandbox.Handle{ID: "agentsandbox:fusion/sandbox-new", TaskID: "sandbox-new", RunnerAccess: access}
			record := persistedRecord{TaskID: "task-42", WorkspaceID: "workspace-42", SandboxID: "sandbox-old", SandboxDeleted: true, RuntimeGeneration: 3,
				Restore: &persistedRestore{State: RestorePreparing, TargetRuntimeGeneration: 4, NewSandbox: handle}}
			tc.change(&record)
			manager := &Manager{provider: &fakeProvider{runnerAccess: access}, tokenKey: []byte("0123456789abcdef0123456789abcdef"),
				records: map[string]persistedRecord{record.TaskID: record}, routes: map[string]*route{record.TaskID: {workspaceID: record.WorkspaceID}}}
			resolved, err := manager.ResolveRunnerControlRoute(t.Context(), "sandbox-new")
			if tc.denied {
				if err == nil {
					t.Fatal("invalid restore intent exposed a control route")
				}
				return
			}
			if err != nil || resolved.Upstream != access.Endpoint || resolved.RuntimeGeneration != uint64(record.Restore.TargetRuntimeGeneration) || resolved.UpstreamBearer != manager.runnerToken("sandbox-new") || resolved.UpstreamBearer == manager.runnerToken("sandbox-old") {
				t.Fatalf("preparing restore route = %#v, %v", resolved, err)
			}
			for _, generation := range []uint64{3, 4} {
				if _, err := manager.ResolveSandboxRoute(t.Context(), record.WorkspaceID, record.TaskID, generation); err == nil {
					t.Fatal("preparing restore became visible to the browser")
				}
			}
			if _, err := manager.ResolveRunnerControlRoute(t.Context(), "unrelated"); err == nil {
				t.Fatal("unknown sandbox gained a control route")
			}
		})
	}
}
