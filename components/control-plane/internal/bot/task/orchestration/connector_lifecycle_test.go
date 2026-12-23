package remotetask

import (
	"context"
	"errors"
	"strings"
	"testing"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	customconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/custom"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func lifecycleConnectorResolver(t *testing.T, owner, workspace string, revoked bool, calls *int) ConnectorSecretResolver {
	t.Helper()
	return func(_ context.Context, userID, ws, id string) (customconnector.SelectedConnection, sandbox.SecretMaterial, error) {
		*calls++
		if userID != owner || ws != workspace || id != "jira-work" {
			t.Fatal("Connector scope changed")
		}
		if revoked {
			return customconnector.SelectedConnection{}, nil, customconnector.ErrAuthorization
		}
		return customconnector.SelectedConnection{ID: id, Revision: 2, AuthorizationRevision: 99, EnvironmentName: "JIRA_TOKEN"}, sandbox.SecretMaterial{"JIRA_TOKEN": []byte("current-selected-token")}, nil
	}
}

func TestTaskCreationLeasesOnlySelectedConnectorToItsMCP(t *testing.T) {
	for _, revoked := range []bool{false, true} {
		t.Run(map[bool]string{false: "selected", true: "revoked"}[revoked], func(t *testing.T) {
			request, resolution := taskConnectorFixture()
			config, provider := gatewayTaskConfig(t, resolution.Lock, artifactruntime.Payload{})
			calls := 0
			config.ResolveSelectedConnector = lifecycleConnectorResolver(t, request.CreatedByUserID, request.WorkspaceID, revoked, &calls)
			manager, err := New(t.Context(), config)
			if err != nil {
				t.Fatal(err)
			}
			manager.Close()
			request.IdempotencyKey, request.Repository, request.BaseBranch = "selected-connector", "SkyMythos-ai/fusion-harness", "main"
			request.FlowID, request.FlowVersion, request.ExecutableFlow = "feature-delivery", "1.4.2", testExecutableFlow()
			lease := gatewayCreationLease(t, manager, request)
			_, err = manager.createTaskPipeline(t.Context(), &lease, lease.Record)
			if calls != 1 {
				t.Fatalf("selected resolution count=%d", calls)
			}
			if revoked {
				if !errors.Is(err, taskcontract.ErrTaskCredentialsRequired) || provider.createCount != 0 {
					t.Fatalf("revoked selection reached Sandbox: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			assertSelectedMCPLease(t, provider)
			record, err := manager.repository.Get(t.Context(), lease.Record.TaskID)
			if err != nil || len(record.CapabilityLock.ConnectorBindings) != 1 || record.CapabilityLock.ConnectorBindings[0].Revision != 2 {
				t.Fatalf("selection not frozen: %v", err)
			}
		})
	}
}

func TestTaskRuntimeRestoreResolvesFrozenConnectorOnly(t *testing.T) {
	for _, revoked := range []bool{false, true} {
		t.Run(map[bool]string{false: "selected", true: "revoked"}[revoked], func(t *testing.T) {
			manager, provider, coordinator, _, _ := newRestoreTestManager(t)
			record := manager.records["task-restore"]
			record.Restore = &persistedRestore{State: RestorePreparing, TargetRuntimeGeneration: 2}
			request, resolution := taskConnectorFixture()
			record.Request.ConnectorSelections = request.ConnectorSelections
			record.CapabilityLock = resolution.Lock
			record.CapabilityLock.ConnectorBindings = []sandbox.ConnectorBindingLock{{CapabilityID: "public/issues", Slot: "jira", ConnectorID: "jira-work", Revision: 2}}
			manager.refreshCapabilities = func(context.Context, CreateRequest, string, sandbox.CapabilityLock) (CapabilityResolution, error) {
				return resolution, nil
			}
			calls := 0
			manager.resolveSelectedConnector = lifecycleConnectorResolver(t, record.Request.CreatedByUserID, record.Request.WorkspaceID, revoked, &calls)
			_, _, restored, err := manager.prepareRestoredRuntime(t.Context(), record, coordinator.verifyResult, 2)
			if calls != 1 {
				t.Fatalf("selected resolution count=%d", calls)
			}
			if revoked {
				if !errors.Is(err, taskcontract.ErrTaskCredentialsRequired) || provider.createCount != 0 {
					t.Fatalf("revoked restore created Sandbox: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			assertSelectedMCPLease(t, provider)
			if len(restored.CapabilityLock.ConnectorBindings) != 1 || restored.CapabilityLock.ConnectorBindings[0].ConnectorID != "jira-work" {
				t.Fatal("restore changed selection")
			}
		})
	}
}

func TestTaskReplacementRenewsOnlyFrozenSelectedConnector(t *testing.T) {
	for _, revoked := range []bool{false, true} {
		t.Run(map[bool]string{false: "selected", true: "revoked"}[revoked], func(t *testing.T) {
			manager, record, runtime, broker := replacementFixture(t)
			request, resolution := taskConnectorFixture()
			record.Request.ConnectorSelections = request.ConnectorSelections
			record.CapabilityLock = resolution.Lock
			record.CapabilityLock.ConnectorBindings = []sandbox.ConnectorBindingLock{{CapabilityID: "public/issues", Slot: "jira", ConnectorID: "jira-work", Revision: 2}}
			record.FrozenLifecycleSpec.Bootstrap.Capabilities = record.CapabilityLock
			manager.refreshCapabilities = func(context.Context, CreateRequest, string, sandbox.CapabilityLock) (CapabilityResolution, error) {
				return resolution, nil
			}
			calls := 0
			manager.resolveSelectedConnector = lifecycleConnectorResolver(t, record.Request.CreatedByUserID, record.Request.WorkspaceID, revoked, &calls)
			prepared, _, err := manager.prepareCreationReplacement(t.Context(), record, runtime)
			if calls != 1 {
				t.Fatalf("selected resolution count=%d", calls)
			}
			if revoked {
				if !errors.Is(err, taskcontract.ErrTaskCredentialsRequired) || len(broker.issued) != 0 {
					t.Fatalf("revoked replacement issued leases: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, lease := range broker.issued {
				if strings.HasSuffix(lease.Audience, ":connectors") {
					t.Fatal("replacement issued a global Connector lease")
				}
				if lease.Audience == "mcp:public/issues" {
					material, err := broker.Exchange(t.Context(), lease, lease.Audience)
					if err != nil || string(material["JIRA_TOKEN"]) != "current-selected-token" {
						t.Fatal("selected MCP lease lost", err)
					}
					found = true
				}
			}
			if !found || len(prepared.CapabilityLock.ConnectorBindings) != 1 {
				t.Fatal("replacement did not preserve selected binding")
			}
		})
	}
}

func assertSelectedMCPLease(t *testing.T, provider *fakeProvider) {
	t.Helper()
	if provider.material["mcp:public/issues"]["JIRA_TOKEN"] != "current-selected-token" {
		t.Fatal("selected MCP did not receive its credential")
	}
	for audience, material := range provider.material {
		if strings.HasSuffix(audience, ":connectors") {
			t.Fatal("global Connector lease remains")
		}
		if audience != "mcp:public/issues" && material["JIRA_TOKEN"] != "" {
			t.Fatal("credential delivered outside selected MCP")
		}
	}
}
