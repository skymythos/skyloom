package agentshttp

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

type authorizationStore struct {
	agentsservice.Store
	run        automation.Run
	revision   automation.Revision
	definition automation.Definition
}

func (s authorizationStore) GetRun(context.Context, string, string) (automation.Run, error) {
	return s.run, nil
}
func (s authorizationStore) GetRevision(context.Context, string, string, uint64) (automation.Revision, error) {
	return s.revision, nil
}
func (s authorizationStore) GetDefinition(context.Context, string, string) (automation.Definition, error) {
	return s.definition, nil
}
func (s authorizationStore) AssignAgent(_ context.Context, _, _, _ string, def automation.Definition, _ uint64) (automation.Definition, error) {
	return def, nil
}

func callbackFixture(t *testing.T) (Handler, string, automation.AttemptAuthorizationCheck) {
	t.Helper()
	ref := &automation.AgentReference{AssetID: "a", ReleaseID: "r", Version: "1.0.0", Digest: "d"}
	def := automation.Definition{ID: "d", WorkspaceID: "w", Name: "Flow", Revision: 1, RunAs: "member", ExecutionClass: "job", Activation: "manual", Graph: automation.Graph{WorkNodes: []automation.Node{{ID: "a", Name: "Agent", AgentRef: ref, Task: "Return JSON", Prompt: "Return JSON", RolePrompt: "Role", Model: "gateway::model", ModelMode: "fixed", RuntimeID: "codex", Timeout: "1m", Retries: "0"}}}}
	revision, err := automation.Freeze(def, nil)
	if err != nil {
		t.Fatal(err)
	}
	run := automation.Run{ID: "automation-0123456789abcdef0123456789abcdef", WorkspaceID: "w", DefinitionID: "d", Revision: 1, RunAs: "member", Digest: revision.Digest, Status: "running", ExecutionGeneration: 1}
	key := strings.Repeat("k", 32)
	claim, _ := json.Marshal(map[string]any{"workspace": "w", "run": run.ID, "digest": run.Digest, "generation": 1, "expires": time.Now().Add(time.Hour).Unix()})
	body := base64.RawURLEncoding.EncodeToString(claim)
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte("automation-attempt-v1\x00" + body))
	token := body + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	service := &agentsservice.Service{Store: authorizationStore{run: run, revision: revision, definition: def}, Gate: &agentsservice.AttemptGate{Key: []byte(key)}, Agents: trialHub{}, Resolve: func(context.Context, iam.Principal, automation.Definition) ([]automation.Capability, error) {
		return nil, nil
	}, Principals: func(context.Context, string) (iam.Principal, error) { return workspaceMember(), nil }}
	return Handler{Service: service}, token, automation.AttemptAuthorizationCheck{NodeID: "a", RunID: run.ID, Digest: run.Digest}
}

func TestAttemptAuthorizationHTTPBindsPlanAndRefusesMalformedCalls(t *testing.T) {
	handler, token, check := callbackFixture(t)
	raw, _ := json.Marshal(check)
	for _, tc := range []struct {
		method, body, token string
		status              int
	}{
		{"POST", string(raw), token, 204},
		{"POST", string(raw), "bad", 403},
		{"GET", string(raw), token, 405},
		{"POST", `{}`, token, 400},
		{"POST", string(raw) + `{}`, token, 400},
	} {
		r := httptest.NewRequest(tc.method, "/internal/automation/authorize", strings.NewReader(tc.body))
		r.Header.Set("Authorization", "Bearer "+tc.token)
		w := httptest.NewRecorder()
		handler.AttemptAuthorizationHandler(w, r)
		if w.Code != tc.status {
			t.Fatal(w.Code, w.Body.String(), tc.status)
		}
	}
	r := httptest.NewRequest("POST", "/internal/automation/authorize", strings.NewReader(string(raw)))
	w := httptest.NewRecorder()
	(Handler{}).AttemptAuthorizationHandler(w, r)
	if w.Code != 503 {
		t.Fatal(w.Code)
	}
}

func TestNodeAssignmentHTTPRequiresEmployeeReferenceAndIdempotency(t *testing.T) {
	handler, _, _ := callbackFixture(t)
	raw := `{"workspaceId":"w","definitionId":"d","nodeId":"a","agentRef":{"employeeId":"employee","employeeRevision":1},"expectedRevision":1}`
	for _, tc := range []struct {
		body, key string
		status    int
	}{
		{raw, "assign", 200},
		{raw, "", 400},
		{`{"workspaceId":"w","definitionId":"d","nodeId":"a","agentRef":{"assetId":"a","releaseId":"r","version":"1.0.0","digest":"d"},"expectedRevision":1}`, "legacy-hub", 400},
		{strings.Replace(raw, `"nodeId":"a"`, `"nodeId":"missing"`, 1), "assign", 404},
		{`{"workspaceId":"w","definitionId":"d","nodeId":"a"}`, "assign", 400},
	} {
		w := serveLifecycle(handler, "POST", "/api/v1/cowork/node-assign", tc.body, tc.key)
		if w.Code != tc.status {
			t.Fatal(w.Code, w.Body.String())
		}
	}
}
