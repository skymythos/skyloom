package contracts_test

import (
	"testing"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/runner/v1"
	sandboxaccessv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/sandboxaccess/v1"
	"google.golang.org/protobuf/reflect/protoreflect"
)

func TestSandboxAccessV1OwnsTaskScopedRouteResolution(t *testing.T) {
	services := sandboxaccessv1.File_fusion_sandboxaccess_v1_access_proto.Services()
	resolver := serviceByName(t, services, "SandboxAccessService")
	resolve := resolver.Methods().ByName("ResolveRoute")
	if resolve == nil || resolve.IsStreamingClient() || resolve.IsStreamingServer() {
		t.Fatal("SandboxAccessService.ResolveRoute must be unary")
	}
	grant := resolve.Input().Fields().ByName("grant")
	app := resolve.Input().Fields().ByName("app")
	if grant == nil || string(grant.Message().FullName()) != "fusion.sandboxaccess.v1.SandboxAccessGrant" || app == nil || string(app.Enum().FullName()) != "fusion.sandboxaccess.v1.SandboxApp" {
		t.Fatal("ResolveRoute must carry a sealed-grant projection and explicit app")
	}
}

func TestRunnerV1UsesFrozenInputAndStreamingProjection(t *testing.T) {
	services := runnerv1.File_fusion_runner_v1_runner_proto.Services()
	runner := serviceByName(t, services, "RunnerService")
	watch := runner.Methods().ByName("WatchExecution")
	if watch == nil || watch.IsStreamingClient() || !watch.IsStreamingServer() {
		t.Fatal("WatchExecution must be a server stream")
	}
	if string(watch.Input().FullName()) != "fusion.runner.v1.WatchExecutionRequest" {
		t.Fatalf("WatchExecution input = %s", watch.Input().FullName())
	}

	start := runner.Methods().ByName("StartExecution")
	if start == nil {
		t.Fatal("RunnerService is missing StartExecution")
	}
	specField := start.Input().Fields().ByName("spec")
	if specField == nil || string(specField.Message().FullName()) != "fusion.runner.v1.FrozenExecutionSpec" {
		t.Fatal("StartExecution must accept a FrozenExecutionSpec")
	}

	importRuntime := runner.Methods().ByName("ImportRuntime")
	if importRuntime == nil || !importRuntime.IsStreamingClient() || importRuntime.IsStreamingServer() {
		t.Fatal("ImportRuntime must be a client stream")
	}
}

func serviceByName(t *testing.T, services protoreflect.ServiceDescriptors, name protoreflect.Name) protoreflect.ServiceDescriptor {
	t.Helper()
	service := services.ByName(name)
	if service == nil {
		t.Fatalf("service %s is missing", name)
	}
	return service
}
