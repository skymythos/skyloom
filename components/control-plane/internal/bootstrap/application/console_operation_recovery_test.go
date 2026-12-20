package application

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	httpemployee "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/employee"
)

type consoleEmployeeStore struct{ employee.Store }

func (consoleEmployeeStore) Transaction(_ context.Context, _ string, run func(employee.Transaction) error) error {
	return run(consoleEmployeeRoot{})
}

func (consoleEmployeeStore) List(_ context.Context, _ string, _ employee.ListRequest) ([]employee.Instance, int, error) {
	root, _ := (consoleEmployeeRoot{}).FindRoot()
	return []employee.Instance{root}, 1, nil
}

type consoleEmployeeRoot struct{ employee.Transaction }

func (consoleEmployeeRoot) FindRoot() (employee.Instance, error) {
	return employee.Instance{EmployeeID: "root-a", OwnerUserID: "a", Kind: employee.Root, Lifecycle: employee.Active}, nil
}

type consoleEmployeeReadiness struct{ scopes []employee.ExecutionScope }

func (probe *consoleEmployeeReadiness) CheckReadiness(_ context.Context, _ iam.Principal, _ employee.Instance, scope employee.ExecutionScope) (employee.Readiness, error) {
	probe.scopes = append(probe.scopes, scope)
	return employee.Readiness{State: employee.Ready}, nil
}

func consoleEmployeeQueryFixture(t *testing.T) (*consoleAssetOperations, []agentruntime.RuntimeTool, *consoleEmployeeReadiness, *int) {
	t.Helper()
	bridge, mux, identities, external := newPlatformBridgeFixture(t)
	proposals, err := workspaceagent.NewProposalService(chattest.NewMemoryProposalRepository())
	if err != nil {
		t.Fatal(err)
	}
	operations := &consoleAssetOperations{bridge: bridge, proposals: proposals}
	probe := &consoleEmployeeReadiness{}
	directory := employee.New(employee.Config{Store: consoleEmployeeStore{}, Readiness: probe})
	handler := httpemployee.New(httpemployee.Config{Service: directory})
	calls := new(int)
	mux.Handle("GET /api/v1/employees/list", bridge.Authenticator(external).Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*calls++
		handler.ServeHTTP(w, r)
	})))
	mux.Handle("GET /api/v1/account/ai-instructions-get", bridge.Authenticator(external).Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.URL.Query()) != 0 {
			t.Errorf("personal API received unexpected query fields: %v", r.URL.Query())
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{}}`))
	})))
	tools, _, err := operations.ResolveTurnTools(t.Context(), identities.users["a"], "workspace-a", "chat", "turn")
	if err != nil {
		t.Fatal(err)
	}
	consoleCall(t, tools, platformDescribeTool, map[string]any{"operationId": "employeesList"})
	return operations, tools, probe, calls
}

func consoleInvokeRaw(t *testing.T, tools []agentruntime.RuntimeTool, name string, input any) (json.RawMessage, error) {
	t.Helper()
	raw, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools {
		if tool.Definition().ProviderName() == name {
			return tool.Execute(t.Context(), agentruntime.RuntimeToolCall{Name: name, TurnID: "turn", WorkspaceID: "workspace-a", Arguments: raw})
		}
	}
	t.Fatalf("missing %s", name)
	return nil, nil
}

func TestConsoleReadDefaultsOnlyDeclaredWorkspaceScope(t *testing.T) {
	t.Parallel()
	_, tools, probe, calls := consoleEmployeeQueryFixture(t)
	raw := consoleCall(t, tools, platformInvokeTool, map[string]any{"operationId": "employeesList", "query": map[string]any{}})
	if platformBridgeStatus(t, raw) != "completed" || *calls != 1 || len(probe.scopes) != 1 || probe.scopes[0].WorkspaceID != "workspace-a" {
		t.Fatalf("read=%s calls=%d scopes=%+v", raw, *calls, probe.scopes)
	}
	consoleCall(t, tools, platformDescribeTool, map[string]any{"operationId": "personalInstructionsGet"})
	raw = consoleCall(t, tools, platformInvokeTool, map[string]any{"operationId": "personalInstructionsGet"})
	if platformBridgeStatus(t, raw) != "completed" {
		t.Fatalf("personal query=%s", raw)
	}
}

func TestConsoleReadPreservesExplicitScopeAndOriginalAuthorization(t *testing.T) {
	t.Parallel()
	_, tools, probe, calls := consoleEmployeeQueryFixture(t)
	raw, err := consoleInvokeRaw(t, tools, platformInvokeTool, map[string]any{"operationId": "employeesList", "query": map[string]any{"workspaceId": "workspace-b"}})
	if err != nil || platformBridgeStatus(t, raw) != "rejected" || !strings.Contains(string(raw), `"httpStatus":403`) || *calls != 1 || len(probe.scopes) != 0 {
		t.Fatalf("foreign workspace read=%s err=%v calls=%d scopes=%+v", raw, err, *calls, probe.scopes)
	}
}

func TestConsoleReadAllowsOneCorrectionAfterRealEmployeeRejection(t *testing.T) {
	t.Parallel()
	_, tools, _, calls := consoleEmployeeQueryFixture(t)
	raw := consoleCall(t, tools, platformInvokeTool, map[string]any{"operationId": "employeesList", "query": map[string]any{"size": 101}})
	if platformBridgeStatus(t, raw) != "rejected" || !strings.Contains(string(raw), "employee.invalid_request") {
		t.Fatalf("invalid employee page=%s", raw)
	}
	raw = consoleCall(t, tools, platformInvokeTool, map[string]any{"operationId": "employeesList", "query": map[string]any{"size": 20}})
	if platformBridgeStatus(t, raw) != "completed" || *calls != 2 {
		t.Fatalf("corrected page=%s calls=%d", raw, *calls)
	}
}

func TestConsoleReadStopsRepeatedBusinessFailureAcrossDescribeAndQueryChanges(t *testing.T) {
	t.Parallel()
	_, tools, _, calls := consoleEmployeeQueryFixture(t)
	consoleCall(t, tools, platformInvokeTool, map[string]any{"operationId": "employeesList", "query": map[string]any{"size": 101}})
	consoleCall(t, tools, platformSearchTool, map[string]any{"query": "employees"})
	consoleCall(t, tools, platformDescribeTool, map[string]any{"operationId": "employeesList"})
	_, err := consoleInvokeRaw(t, tools, platformInvokeTool, map[string]any{"operationId": "employeesList", "query": map[string]any{"size": 201}})
	if err == nil || *calls != 2 {
		t.Fatalf("repeated business rejection did not stop: err=%v calls=%d", err, *calls)
	}
	_, err = consoleInvokeRaw(t, tools, platformSearchTool, map[string]any{"query": "employees"})
	if err == nil {
		t.Fatal("terminal session resumed searching")
	}
}

func TestConsoleReadNeverRepairsExplicitInvalidWorkspace(t *testing.T) {
	t.Parallel()
	for name, value := range map[string]any{"empty": "", "null": nil} {
		t.Run(name, func(t *testing.T) {
			_, tools, probe, calls := consoleEmployeeQueryFixture(t)
			raw := consoleCall(t, tools, platformInvokeTool, map[string]any{"operationId": "employeesList", "query": map[string]any{"workspaceId": value}})
			if platformBridgeStatus(t, raw) != "invalid_request" || *calls != 0 || len(probe.scopes) != 0 {
				t.Fatalf("invalid scope silently repaired: result=%s calls=%d scopes=%+v", raw, *calls, probe.scopes)
			}
		})
	}
}

func TestConsoleReadDiagnosticsOmitValuesAndUntrustedFieldNames(t *testing.T) {
	t.Parallel()
	operations, tools, _, _ := consoleEmployeeQueryFixture(t)
	var logs bytes.Buffer
	operations.logger = slog.New(slog.NewJSONHandler(&logs, nil))
	consoleCall(t, tools, platformInvokeTool, map[string]any{"operationId": "employeesList", "query": map[string]any{"lifecycle": "private-query-value", "size": 101}})
	_, err := consoleInvokeRaw(t, tools, platformInvokeTool, map[string]any{"operationId": "employeesList", "query": map[string]any{"private-field-name": "private-field-value"}, "body": map[string]any{"token": "private-body-value"}})
	if err == nil {
		t.Fatal("second invalid query did not terminate")
	}
	for _, secret := range []string{"private-query-value", "private-field-name", "private-field-value", "private-body-value"} {
		if strings.Contains(logs.String(), secret) {
			t.Fatalf("private input appeared in structural diagnostics: %s", secret)
		}
	}
	for _, required := range []string{`"turn_id":"turn"`, `"operation_id":"employeesList"`, `"http_status":400`, `"business_code":"employee.invalid_request"`, `"query_fields":["lifecycle","size","workspaceId"]`, `"workspace_defaulted":true`, `"undeclared_query_fields":1`, `"stop_retry":true`} {
		if !strings.Contains(logs.String(), required) {
			t.Fatalf("missing diagnostic %s in %s", required, logs.String())
		}
	}
}

func TestConsolePublicationScopeAndRevisionAreFrozenWithoutDefaults(t *testing.T) {
	t.Parallel()
	operations, identities, calls := consolePublishFixture(t)
	tools, _, _ := operations.ResolveTurnTools(t.Context(), identities.users["a"], "workspace-a", "chat", "turn")
	consoleCall(t, tools, platformDescribeTool, map[string]any{"operationId": "marketplaceAssetPublish"})
	body := map[string]any{"assetId": "definition", "scope": "workspace", "version": "3.0.0", "notes": "first", "expectedRevision": 7}
	raw := consoleCall(t, tools, platformInvokeTool, map[string]any{"operationId": "marketplaceAssetPublish", "body": body})
	var result struct {
		ProposalID string `json:"proposalId"`
	}
	if json.Unmarshal(raw, &result) != nil || result.ProposalID == "" {
		t.Fatalf("proposal=%s", raw)
	}
	proposal, err := operations.proposals.Get(t.Context(), identities.users["a"], "workspace-a", result.ProposalID)
	if err != nil {
		t.Fatal(err)
	}
	var payload workspaceagent.AssetPublishOperation
	if json.Unmarshal(proposal.Payload, &payload) != nil {
		t.Fatal("invalid publication payload")
	}
	var frozen map[string]any
	if json.Unmarshal(payload.Body, &frozen) != nil || frozen["workspaceId"] != nil || frozen["scope"] != "workspace" || frozen["version"] != "3.0.0" || frozen["expectedRevision"] != float64(7) || len(payload.Query) != 0 || *calls != 0 {
		t.Fatalf("publication changed or executed: body=%s query=%+v calls=%d", payload.Body, payload.Query, *calls)
	}
}

func TestEmployeeListWithoutWorkspaceIsNotInherentlyInvalid(t *testing.T) {
	t.Parallel()
	operations, _, probe, calls := consoleEmployeeQueryFixture(t)
	raw, err := operations.bridge.Invoke(t.Context(), "a", "unscoped-read", "employeesList", nil, nil)
	if err != nil || platformBridgeStatus(t, raw) != "completed" || *calls != 1 || len(probe.scopes) != 1 || probe.scopes[0].WorkspaceID != "" {
		t.Fatalf("unscoped employee query=%s err=%v scopes=%+v", raw, err, probe.scopes)
	}
}
