package remotetask

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	customconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/custom"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func taskConnectorFixture() (CreateRequest, CapabilityResolution) {
	request := CreateRequest{CreatedByUserID: "user-a", WorkspaceID: "workspace-a", ConnectorSelections: []taskcontract.ConnectorSelection{{CapabilityID: "public/issues", Slot: "jira", ConnectorID: "jira-work"}}}
	resolution := CapabilityResolution{Lock: sandbox.CapabilityLock{
		Version:       sandbox.CapabilityLockVersion,
		LocalMCP:      []sandbox.LocalMCPLock{{ID: "public/issues", ServerName: "issues", Version: "1.0.0", Image: "registry.example/issues@sha256:" + strings.Repeat("a", 64), Transport: "streamable-http", Port: 28000, EndpointPath: "/mcp", HealthPath: "/healthz", Required: true, ConnectorSlots: []string{"jira"}}},
		StageProfiles: []sandbox.StageCapabilityProfile{{WorkNodeID: "understand", MCP: []string{"public/issues"}}},
	}}
	return request, resolution
}

func selectedTaskResolver(t *testing.T, calls *[]string) ConnectorSecretResolver {
	t.Helper()
	return func(_ context.Context, owner, ws, id string) (customconnector.SelectedConnection, sandbox.SecretMaterial, error) {
		*calls = append(*calls, id)
		if owner != "user-a" || ws != "workspace-a" || id != "jira-work" {
			return customconnector.SelectedConnection{}, nil, customconnector.ErrForbidden
		}
		return customconnector.SelectedConnection{ID: id, Revision: 2, AuthorizationRevision: 9, EnvironmentName: "JIRA_TOKEN"}, sandbox.SecretMaterial{"JIRA_TOKEN": []byte("selected-secret")}, nil
	}
}

func TestTaskConnectorSelectionUsesOnlySelectedMCPAndFreezesReference(t *testing.T) {
	request, resolution := taskConnectorFixture()
	resolution.Lock.LocalMCP = append(resolution.Lock.LocalMCP, sandbox.LocalMCPLock{ID: "public/other"})
	var calls []string
	m := &Manager{resolveSelectedConnector: selectedTaskResolver(t, &calls)}
	if err := m.resolveTaskConnectors(t.Context(), request, &resolution, nil); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(calls, []string{"jira-work"}) || len(resolution.MCPSecrets) != 1 || string(resolution.MCPSecrets["public/issues"]["JIRA_TOKEN"]) != "selected-secret" {
		t.Fatal("unselected Connector or MCP received credentials")
	}
	want := []sandbox.ConnectorBindingLock{{CapabilityID: "public/issues", Slot: "jira", ConnectorID: "jira-work", Revision: 2}}
	if !reflect.DeepEqual(resolution.Lock.ConnectorBindings, want) {
		t.Fatalf("bindings=%+v", resolution.Lock.ConnectorBindings)
	}
	encoded, _ := json.Marshal(resolution.Lock)
	if strings.Contains(string(encoded), "selected-secret") {
		t.Fatal("credential persisted in lock")
	}
	frozen := resolution.Lock
	resolution.MCPSecrets = nil
	if err := m.resolveTaskConnectors(t.Context(), request, &resolution, &frozen); err != nil {
		t.Fatal(err)
	}
}

func TestTaskWithoutConnectorRequirementsDoesNotResolveCredentials(t *testing.T) {
	m := &Manager{resolveSelectedConnector: func(context.Context, string, string, string) (customconnector.SelectedConnection, sandbox.SecretMaterial, error) {
		t.Fatal("unselected credential was resolved")
		return customconnector.SelectedConnection{}, nil, errors.New("unused expired authorization")
	}}
	resolution := CapabilityResolution{}
	if err := m.resolveTaskConnectors(t.Context(), CreateRequest{}, &resolution, nil); err != nil {
		t.Fatal(err)
	}
	if resolution.MCPSecrets != nil || resolution.Lock.ConnectorBindings != nil {
		t.Fatal("empty task acquired Connector material")
	}
}

func TestTaskConnectorSelectionRejectsMissingUnknownAndForeignChoices(t *testing.T) {
	for _, name := range []string{"missing", "duplicate", "unknown MCP", "unknown slot", "foreign owner", "foreign workspace", "foreign connection"} {
		t.Run(name, func(t *testing.T) {
			request, resolution := taskConnectorFixture()
			switch name {
			case "missing":
				request.ConnectorSelections = nil
			case "duplicate":
				request.ConnectorSelections = append(request.ConnectorSelections, request.ConnectorSelections[0])
			case "unknown MCP":
				request.ConnectorSelections[0].CapabilityID = "public/other"
			case "unknown slot":
				request.ConnectorSelections[0].Slot = "other"
			case "foreign owner":
				request.CreatedByUserID = "user-b"
			case "foreign workspace":
				request.WorkspaceID = "workspace-b"
			case "foreign connection":
				request.ConnectorSelections[0].ConnectorID = "jira-other"
			}
			var calls []string
			m := &Manager{resolveSelectedConnector: selectedTaskResolver(t, &calls)}
			if err := m.resolveTaskConnectors(t.Context(), request, &resolution, nil); err == nil {
				t.Fatal("invalid selection accepted")
			}
			if resolution.MCPSecrets != nil {
				t.Fatal("rejected selection acquired credentials")
			}
		})
	}
}

func TestTaskConnectorFrozenBindingRejectsChangesAndRevocation(t *testing.T) {
	for _, name := range []string{"config revision", "connection", "missing frozen binding", "revoked", "normal refresh", "provider failure"} {
		t.Run(name, func(t *testing.T) {
			request, resolution := taskConnectorFixture()
			var calls []string
			m := &Manager{resolveSelectedConnector: selectedTaskResolver(t, &calls)}
			if err := m.resolveTaskConnectors(t.Context(), request, &resolution, nil); err != nil {
				t.Fatal(err)
			}
			frozen := resolution.Lock
			resolution.MCPSecrets = nil
			switch name {
			case "normal refresh":
				m.resolveSelectedConnector = func(context.Context, string, string, string) (customconnector.SelectedConnection, sandbox.SecretMaterial, error) {
					return customconnector.SelectedConnection{ID: "jira-work", Revision: 2, AuthorizationRevision: 10, EnvironmentName: "JIRA_TOKEN"}, sandbox.SecretMaterial{"JIRA_TOKEN": []byte("refreshed")}, nil
				}
			case "config revision":
				frozen.ConnectorBindings = append([]sandbox.ConnectorBindingLock(nil), frozen.ConnectorBindings...)
				frozen.ConnectorBindings[0].Revision++
			case "connection":
				request.ConnectorSelections[0].ConnectorID = "another"
			case "missing frozen binding":
				frozen.ConnectorBindings = nil
			case "revoked", "provider failure":
				m.resolveSelectedConnector = func(context.Context, string, string, string) (customconnector.SelectedConnection, sandbox.SecretMaterial, error) {
					if name == "provider failure" {
						return customconnector.SelectedConnection{}, nil, customconnector.ErrProvider
					}
					return customconnector.SelectedConnection{}, nil, customconnector.ErrAuthorization
				}
			}
			err := m.resolveTaskConnectors(t.Context(), request, &resolution, &frozen)
			if name == "normal refresh" {
				if err != nil || string(resolution.MCPSecrets["public/issues"]["JIRA_TOKEN"]) != "refreshed" {
					t.Fatal("normal refresh did not renew the selected credential", err)
				}
				return
			}
			if name == "provider failure" {
				if !errors.Is(err, customconnector.ErrProvider) {
					t.Fatal(err)
				}
				return
			}
			if !errors.Is(err, taskcontract.ErrTaskCredentialsRequired) || resolution.MCPSecrets != nil {
				t.Fatalf("frozen selection accepted: %v", err)
			}
		})
	}
}

func TestTaskConnectorSelectionIsPartOfIdempotentIntent(t *testing.T) {
	request, _ := taskConnectorFixture()
	first, err := creationRequestSHA256(request)
	if err != nil {
		t.Fatal(err)
	}
	request.ConnectorSelections[0].ConnectorID = "another"
	second, err := creationRequestSHA256(request)
	if err != nil || first == second {
		t.Fatal("different connection shares creation identity", err)
	}
	input := []taskcontract.ConnectorSelection{{CapabilityID: " public/issues ", Slot: " jira ", ConnectorID: " jira-work "}}
	normalized, err := normalizeTaskConnectorSelections(input)
	if err != nil || normalized[0].ConnectorID != "jira-work" || input[0].ConnectorID != " jira-work " {
		t.Fatal("selection normalization mutated caller input", err)
	}
}

func TestTaskConnectorRemoteHeaderBindingAndMaterialValidation(t *testing.T) {
	for _, name := range []string{"remote", "wrong header", "wrong id", "missing revision", "missing environment", "empty token", "extra token", "conflicting token", "resolver unavailable"} {
		t.Run(name, func(t *testing.T) {
			request, resolution := taskConnectorFixture()
			resolution.Lock.LocalMCP = nil
			resolution.Lock.RemoteMCP = []sandbox.RemoteMCPLock{{ID: "public/issues", ConnectorSlots: []string{"jira"}, CredentialHeaders: map[string]string{"Authorization": "JIRA_TOKEN"}}}
			connection := customconnector.SelectedConnection{ID: "jira-work", Revision: 2, EnvironmentName: "JIRA_TOKEN"}
			material := sandbox.SecretMaterial{"JIRA_TOKEN": []byte("selected")}
			switch name {
			case "wrong header":
				resolution.Lock.RemoteMCP[0].CredentialHeaders = map[string]string{"Authorization": "OTHER_TOKEN"}
			case "wrong id":
				connection.ID = "other"
			case "missing revision":
				connection.Revision = 0
			case "missing environment":
				connection.EnvironmentName = ""
			case "empty token":
				material["JIRA_TOKEN"] = nil
			case "extra token":
				material["OTHER_TOKEN"] = []byte("other")
			case "conflicting token":
				resolution.MCPSecrets = map[string]sandbox.SecretMaterial{"public/issues": {"JIRA_TOKEN": []byte("different")}}
			}
			m := &Manager{resolveSelectedConnector: func(context.Context, string, string, string) (customconnector.SelectedConnection, sandbox.SecretMaterial, error) {
				return connection, material, nil
			}}
			if name == "resolver unavailable" {
				m.resolveSelectedConnector = nil
			}
			err := m.resolveTaskConnectors(t.Context(), request, &resolution, nil)
			if name == "remote" {
				if err != nil || string(resolution.MCPSecrets["public/issues"]["JIRA_TOKEN"]) != "selected" {
					t.Fatal("remote MCP did not receive the selected header credential", err)
				}
			} else if err == nil {
				t.Fatal("invalid Connector material accepted")
			}
			if name != "resolver unavailable" && !bytes.Equal(material["JIRA_TOKEN"], make([]byte, len(material["JIRA_TOKEN"]))) {
				t.Fatal("resolved credential buffer not cleared")
			}
		})
	}
}

func TestTaskConnectorSelectionRejectsInvalidIntent(t *testing.T) {
	for _, value := range []string{"", "\r\n", strings.Repeat("a", 257)} {
		if _, err := normalizeTaskConnectorSelections([]taskcontract.ConnectorSelection{{CapabilityID: value, Slot: "jira", ConnectorID: "work"}}); err == nil {
			t.Fatal("invalid selection accepted")
		}
	}
	if _, err := normalizeTaskConnectorSelections(make([]taskcontract.ConnectorSelection, 65)); err == nil {
		t.Fatal("unbounded Connector selections accepted")
	}
	values := []taskcontract.ConnectorSelection{{CapabilityID: "public/z", Slot: "a", ConnectorID: "work"}, {CapabilityID: "public/a", Slot: "z", ConnectorID: "work"}, {CapabilityID: "public/a", Slot: "a", ConnectorID: "work"}}
	normalized, err := normalizeTaskConnectorSelections(values)
	if err != nil || normalized[0].Slot != "a" || normalized[0].CapabilityID != "public/a" || values[0].CapabilityID != "public/z" {
		t.Fatal("selection normalization mutated the caller or lost canonical order", err)
	}
}
