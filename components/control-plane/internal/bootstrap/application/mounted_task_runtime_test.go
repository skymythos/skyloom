package application

import (
	"context"
	"errors"
	"strings"
	"testing"

	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	sandboxsettings "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/settings"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxsettingstest"
)

func TestRequestedTaskRuntimeRequiresThisProcessMountedCluster(t *testing.T) {
	t.Parallel()
	const mountedID = "e2b-cluster-a"
	digest := "registry.example/runner@sha256:" + strings.Repeat("a", 64)
	profile := func(id string) sandboxsettings.Profile {
		return sandboxsettings.Profile{Revision: 4, RunnerImage: digest, CPURequestMillis: 250, MemoryRequestMiB: 512, CPULimitMillis: 2000, MemoryLimitMiB: 2048, MaxRetentionSeconds: 3600, ProviderInstanceID: id}
	}
	source := func(id string) func(context.Context, string) (sandboxsettings.Profile, error) {
		return func(context.Context, string) (sandboxsettings.Profile, error) {
			return profile(id), nil
		}
	}
	for _, test := range []struct {
		name      string
		class     string
		mounted   string
		workflow  string
		agents    string
		wantID    string
		wantMount bool
		wantEmpty bool
	}{
		{name: "tasks match the mounted cluster", class: "workflow", mounted: mountedID, workflow: mountedID, agents: "fusion-agent-sandbox-local", wantID: mountedID},
		{name: "agents match the mounted cluster", class: "serverless", mounted: mountedID, workflow: "registered-only", agents: mountedID, wantID: mountedID},
		{name: "tasks reject a builtin cluster while external is mounted", class: "", mounted: mountedID, workflow: "fusion-agent-sandbox-local", agents: mountedID, wantMount: true},
		{name: "agents reject a registered-only cluster", class: "serverless", mounted: mountedID, workflow: mountedID, agents: "registered-only", wantMount: true},
		{name: "tasks reject an empty actual mount", class: "workflow", mounted: "", workflow: mountedID, agents: mountedID, wantMount: true},
		{name: "agents reject an empty actual mount", class: "serverless", mounted: "  ", workflow: mountedID, agents: mountedID, wantMount: true},
		{name: "tasks reject an empty selected cluster", class: "workflow", mounted: mountedID, workflow: "", agents: mountedID, wantEmpty: true},
		{name: "agents reject an empty selected cluster", class: "serverless", mounted: mountedID, workflow: mountedID, agents: " ", wantEmpty: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			selection, err := resolveRequestedTaskRuntimeWithClusters(t.Context(), remotetask.CreateRequest{RuntimeClass: test.class, WorkspaceID: "workspace-a"}, test.mounted, source(test.workflow), source(test.agents), allowMountedCluster, nil)
			switch {
			case test.wantID != "":
				if err != nil || selection.ProviderInstanceID != test.wantID || selection.RunnerImage != digest || selection.Revision != 4 {
					t.Fatalf("selection = %#v, %v", selection, err)
				}
			case test.wantMount:
				if !errors.Is(err, errTaskClusterNotMounted) {
					t.Fatalf("error = %v", err)
				}
			case test.wantEmpty:
				if err == nil || err.Error() != "runtime cluster is not configured" || errors.Is(err, errTaskClusterNotMounted) {
					t.Fatalf("error = %v", err)
				}
			default:
				t.Fatal("case has no expected result")
			}
		})
	}
}

func TestRequestedTaskRuntimeReadsCurrentClusterFacts(t *testing.T) {
	t.Parallel()
	const mountedID = "e2b-cluster-a"
	digest := "registry.example/runner@sha256:" + strings.Repeat("b", 64)
	profile := sandboxsettings.Profile{Revision: 4, RunnerImage: digest, CPURequestMillis: 250, MemoryRequestMiB: 512, CPULimitMillis: 2000, MemoryLimitMiB: 2048, MaxRetentionSeconds: 3600, ProviderInstanceID: mountedID}
	resolve := func(context.Context, string) (sandboxsettings.Profile, error) { return profile, nil }
	usable := runnableCluster(mountedID)
	for _, class := range []string{"workflow", "serverless"} {
		t.Run(class, func(t *testing.T) {
			request := remotetask.CreateRequest{RuntimeClass: class, WorkspaceID: "workspace-a"}
			selection, err := resolveRequestedTaskRuntimeWithClusters(t.Context(), request, mountedID, resolve, resolve, clusterGuard(t, usable), nil)
			if err != nil || selection.ProviderInstanceID != mountedID {
				t.Fatalf("runnable selection = %#v, %v", selection, err)
			}
			constrained := usable
			constrained.Capacity = "constrained"
			if _, err = resolveRequestedTaskRuntimeWithClusters(t.Context(), request, mountedID, resolve, resolve, clusterGuard(t, constrained), nil); err != nil {
				t.Fatalf("constrained capacity error = %v", err)
			}
			for _, fact := range []sandboxsettings.RuntimeCluster{
				func() sandboxsettings.RuntimeCluster { item := usable; item.State = "disabled"; return item }(),
				func() sandboxsettings.RuntimeCluster { item := usable; item.State = "draining"; return item }(),
				func() sandboxsettings.RuntimeCluster { item := usable; item.Capacity = "exhausted"; return item }(),
				func() sandboxsettings.RuntimeCluster {
					item := usable
					item.ProtocolVersions = []string{"other"}
					return item
				}(),
				func() sandboxsettings.RuntimeCluster {
					item := usable
					item.FeatureNames = []string{"bootstrap", "lifecycle"}
					return item
				}(),
			} {
				_, err = resolveRequestedTaskRuntimeWithClusters(t.Context(), request, mountedID, resolve, resolve, clusterGuard(t, fact), nil)
				if !errors.Is(err, sandboxsettings.ErrInvalid) {
					t.Fatalf("fact %#v error = %v", fact, err)
				}
			}
			readErr := errors.New("catalog unavailable")
			_, err = resolveRequestedTaskRuntimeWithClusters(t.Context(), request, mountedID, resolve, resolve, func(context.Context, string) error { return readErr }, nil)
			if !errors.Is(err, readErr) {
				t.Fatalf("catalog read error = %v", err)
			}
			_, err = resolveRequestedTaskRuntimeWithClusters(t.Context(), request, mountedID, resolve, resolve, nil, nil)
			if err == nil || err.Error() != "runtime cluster catalog is unavailable" {
				t.Fatalf("missing catalog error = %v", err)
			}
		})
	}
}

func TestDevelopmentCatalogRequiresMountedPersistentCluster(t *testing.T) {
	t.Parallel()
	const mountedID = "fusion-agent-sandbox-local"
	selection := sandboxsettings.DevelopmentSelection{Revision: 3, DefaultClusterID: mountedID, Image: sandboxsettings.ImageTemplate{ID: "ubuntu-24-04", Image: "registry.example/development:v1"}, Resources: sandboxsettings.ResourceTemplate{ID: "standard"}}
	resolve := func(context.Context, string, string) (sandboxsettings.DevelopmentSelection, error) {
		return selection, nil
	}
	usable := runnableCluster(mountedID)
	usable.ProviderID = "fusion-agent-sandbox"
	usable.FeatureNames = []string{"bootstrap", "lifecycle", "runner-access", "secret-lease"}
	usable.SupportsPersistentWorkspace = true
	got, err := resolveDevelopmentCatalog(t.Context(), "ubuntu-24-04", "standard", mountedID, resolve, developmentGuard(t, usable))
	if err != nil || got.DefaultClusterID != mountedID || got.Revision != 3 {
		t.Fatalf("selection = %#v, %v", got, err)
	}
	taskService := clusterService(t, usable)
	if err = taskService.RequireRunnableTaskCluster(t.Context(), mountedID); !errors.Is(err, sandboxsettings.ErrInvalid) {
		t.Fatalf("task guard accepted an agent-sandbox cluster: %v", err)
	}
	external := runnableCluster(mountedID)
	if err = clusterService(t, external).RequireRunnableTaskCluster(t.Context(), mountedID); err != nil {
		t.Fatalf("task guard rejected e2b cluster: %v", err)
	}
	if _, err = resolveDevelopmentCatalog(t.Context(), "ubuntu-24-04", "standard", mountedID, resolve, clusterService(t, external).RequireRunnableDevelopmentCluster); !errors.Is(err, sandboxsettings.ErrInvalid) {
		t.Fatalf("missing persistent workspace error = %v", err)
	}
	for _, fact := range []sandboxsettings.RuntimeCluster{
		func() sandboxsettings.RuntimeCluster { item := usable; item.State = "disabled"; return item }(),
		func() sandboxsettings.RuntimeCluster { item := usable; item.State = "draining"; return item }(),
		func() sandboxsettings.RuntimeCluster { item := usable; item.Capacity = "exhausted"; return item }(),
		func() sandboxsettings.RuntimeCluster {
			item := usable
			item.FeatureNames = []string{"bootstrap", "lifecycle", "runner-access"}
			return item
		}(),
	} {
		_, err = resolveDevelopmentCatalog(t.Context(), "ubuntu-24-04", "standard", mountedID, resolve, developmentGuard(t, fact))
		if !errors.Is(err, sandboxsettings.ErrInvalid) {
			t.Fatalf("fact %#v error = %v", fact, err)
		}
	}
	other := selection
	other.DefaultClusterID = "e2b-cluster-a"
	otherResolve := func(context.Context, string, string) (sandboxsettings.DevelopmentSelection, error) { return other, nil }
	if _, err = resolveDevelopmentCatalog(t.Context(), "ubuntu-24-04", "standard", mountedID, otherResolve, developmentGuard(t, usable)); !errors.Is(err, errTaskClusterNotMounted) {
		t.Fatalf("other cluster error = %v", err)
	}
	if _, err = resolveDevelopmentCatalog(t.Context(), "ubuntu-24-04", "standard", "", resolve, developmentGuard(t, usable)); !errors.Is(err, errTaskClusterNotMounted) {
		t.Fatalf("empty mount error = %v", err)
	}
}

func allowMountedCluster(context.Context, string) error { return nil }

func clusterGuard(t *testing.T, fact sandboxsettings.RuntimeCluster) func(context.Context, string) error {
	t.Helper()
	return clusterService(t, fact).RequireRunnableTaskCluster
}

func developmentGuard(t *testing.T, fact sandboxsettings.RuntimeCluster) func(context.Context, string) error {
	t.Helper()
	return clusterService(t, fact).RequireRunnableDevelopmentCluster
}

func clusterService(t *testing.T, fact sandboxsettings.RuntimeCluster) *sandboxsettings.Service {
	t.Helper()
	service, err := sandboxsettings.New(t.Context(), sandboxsettingstest.NewMemoryRepository(), sandboxsettings.DefaultCatalog("registry.example/runner:v1", "registry.example/development:v1"))
	if err != nil {
		t.Fatal(err)
	}
	if err = service.SetRuntimeClusters(runtimeClusterFacts{items: []sandboxsettings.RuntimeCluster{fact}}); err != nil {
		t.Fatal(err)
	}
	return service
}

type runtimeClusterFacts struct {
	items []sandboxsettings.RuntimeCluster
}

func (facts runtimeClusterFacts) ListRuntimeClusters(context.Context) ([]sandboxsettings.RuntimeCluster, error) {
	return append([]sandboxsettings.RuntimeCluster(nil), facts.items...), nil
}

func runnableCluster(id string) sandboxsettings.RuntimeCluster {
	return sandboxsettings.RuntimeCluster{ID: id, ProviderID: "e2b", State: "enabled", Capacity: "available", ProtocolVersions: []string{"fusion.provider/v1"}, FeatureNames: []string{"bootstrap", "lifecycle", "runner-access"}, ArtifactKinds: []string{"oci-image"}}
}

func TestRequestedTaskRuntimeSupportsMultiClusterE2BPool(t *testing.T) {
	t.Parallel()
	digest := "registry.example/runner@sha256:" + strings.Repeat("c", 64)
	taskProfile := sandboxsettings.Profile{Revision: 7, RunnerImage: digest, ProviderInstanceID: "e2b-task-cluster"}
	agentsProfile := sandboxsettings.Profile{Revision: 8, RunnerImage: digest, ProviderInstanceID: "e2b-automation-cluster"}
	resolveTask := func(context.Context, string) (sandboxsettings.Profile, error) { return taskProfile, nil }
	resolveAgents := func(context.Context, string) (sandboxsettings.Profile, error) { return agentsProfile, nil }
	poolMounted := func(id string) bool {
		return id == "e2b-task-cluster" || id == "e2b-automation-cluster"
	}

	taskSel, err := resolveRequestedTaskRuntimeWithClusters(t.Context(), remotetask.CreateRequest{RuntimeClass: "workflow", WorkspaceID: "ws"}, "fusion-agent-sandbox-local", resolveTask, resolveAgents, allowMountedCluster, poolMounted)
	if err != nil || taskSel.ProviderInstanceID != "e2b-task-cluster" {
		t.Fatalf("task multi-cluster selection = %#v err=%v", taskSel, err)
	}
	agentsSel, err := resolveRequestedTaskRuntimeWithClusters(t.Context(), remotetask.CreateRequest{RuntimeClass: "serverless", WorkspaceID: "ws"}, "fusion-agent-sandbox-local", resolveTask, resolveAgents, allowMountedCluster, poolMounted)
	if err != nil || agentsSel.ProviderInstanceID != "e2b-automation-cluster" {
		t.Fatalf("agents multi-cluster selection = %#v err=%v", agentsSel, err)
	}
	unmountedResolve := func(context.Context, string) (sandboxsettings.Profile, error) {
		return sandboxsettings.Profile{Revision: 9, RunnerImage: digest, ProviderInstanceID: "e2b-unregistered"}, nil
	}
	if _, err := resolveRequestedTaskRuntimeWithClusters(t.Context(), remotetask.CreateRequest{RuntimeClass: "workflow", WorkspaceID: "ws"}, "", unmountedResolve, resolveAgents, allowMountedCluster, poolMounted); !errors.Is(err, errTaskClusterNotMounted) {
		t.Fatalf("expected errTaskClusterNotMounted, got %v", err)
	}
}
