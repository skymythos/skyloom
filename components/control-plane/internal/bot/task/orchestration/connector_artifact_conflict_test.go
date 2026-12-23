package remotetask

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	customconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/custom"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

// 恢复与重建共享此入口：旧快照中的同名变量不能覆盖刚续租的 Connector 凭据。
func TestFrozenArtifactsCannotOverwriteRenewedSelectedConnector(t *testing.T) {
	request, initial := taskConnectorFixture()
	binding := artifactruntime.Binding{Kind: "mcp", ID: "public/issues", Version: "1.0.0", TemplateVersion: "1"}
	payload := artifactruntime.Payload{EnvironmentID: "default", Configurations: []artifactruntime.Configuration{{
		Binding: binding, SnapshotID: "snapshot", Digest: strings.Repeat("a", 64),
		Content: json.RawMessage(`{"mcpServers":{"issues":{"env":{"JIRA_TOKEN":"selected-secret"}}}}`),
	}}}
	request.ArtifactConfiguration = &artifactruntime.Selection{EnvironmentID: "default", Artifacts: []artifactruntime.Binding{binding}}
	request.ArtifactConfigurationSnapshots = payload.Snapshots()
	var calls []string
	manager := &Manager{resolveSelectedConnector: selectedTaskResolver(t, &calls)}
	if err := applyArtifactMCPConfiguration(payload, &initial); err != nil {
		t.Fatal(err)
	}
	if err := manager.resolveTaskConnectors(t.Context(), request, &initial, nil); err != nil {
		t.Fatal(err)
	}
	manager.resolveArtifactConfiguration = func(context.Context, CreateRequest, string, artifactruntime.Selection) (artifactruntime.Payload, error) {
		return payload, nil
	}
	manager.refreshCapabilities = func(_ context.Context, _ CreateRequest, _ string, lock sandbox.CapabilityLock) (CapabilityResolution, error) {
		return CapabilityResolution{Lock: lock}, nil
	}
	manager.resolveSelectedConnector = func(context.Context, string, string, string) (customconnector.SelectedConnection, sandbox.SecretMaterial, error) {
		return customconnector.SelectedConnection{ID: "jira-work", Revision: 2, AuthorizationRevision: 10, EnvironmentName: "JIRA_TOKEN"}, sandbox.SecretMaterial{"JIRA_TOKEN": []byte("renewed-secret")}, nil
	}
	_, _, err := manager.prepareFrozenCapabilities(t.Context(), request, persistedRecord{TaskID: "task", CapabilityLock: initial.Lock})
	if !errors.Is(err, taskcontract.ErrTaskCredentialsRequired) {
		t.Fatalf("old artifact snapshot silently replaced the current Connector token: %v", err)
	}
}
