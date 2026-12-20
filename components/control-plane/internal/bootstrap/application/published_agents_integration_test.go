package application

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/managedworker"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

type publishedFlowFixture struct {
	server    *httptest.Server
	workspace string
	client    *http.Client
	key       int
}

func newPublishedFlowFixture(t *testing.T) *publishedFlowFixture {
	t.Helper()
	setSmokeEnvironment(t)
	server := httptest.NewUnstartedServer(nil)
	t.Cleanup(server.Close)
	t.Setenv("FUSION_PUBLIC_BASE_URL", "http://"+server.Listener.Addr().String())
	stack := smokeWorkforce(t)
	webDir, err := filepath.Abs("../../../../console/web/dist")
	if err != nil {
		t.Fatal(err)
	}
	stack.rt.foundation.opts.WebDir = webDir
	pool, err := e2bpool.NewPool(e2bpool.ClusterConfig{ClusterID: "flow", Role: e2bpool.RoleAutomation, DefaultTemplate: "tpl", ClientConfig: e2bclient.Config{APIURL: startTestE2BServer(t)}})
	if err != nil {
		t.Fatal(err)
	}
	orch, err := managed.NewOrchestrator(managed.Config{AuthorizeAutomationStep: stack.rt.execution.managedE2B.publishedSteps.Authorize, Pool: pool, Store: managed.NewMemoryStore(), Secrets: managed.NewMemorySecretStore(stack.rt.foundation.keyProvider), Blobs: transcriptstore.NewMemoryBlobSink(), PollInterval: 10 * time.Millisecond,
		NodeExecutor: func(_ context.Context, _ managed.RunRecord, _ *e2bclient.Client, _ e2bclient.EnvdTarget, node managed.NodeSpec) (managed.NodeResult, error) {
			if node.Automation == nil || node.Model.APIKey == "" || node.Model.ModelID != "fake-model" {
				return managed.NodeResult{}, fmt.Errorf("published model was not bound")
			}
			return managed.NodeResult{OutputText: node.Model.Instructions + " / " + node.Prompt}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	orch.Start(stack.life.Context())
	t.Cleanup(orch.Stop)
	stack.rt.execution.managedE2B.worker, err = managedworker.New(orch, "flow")
	if err != nil {
		t.Fatal(err)
	}
	layer, err := assembleHTTP(stack.life, stack.mux, stack.rt, stack.c)
	if err != nil {
		t.Fatal(err)
	}
	server.Config.Handler = layer.servers.console.Handler
	server.Start()
	identities := stack.rt.foundation.identity.service
	const email, password = "workflow@fusion-local.test", "local-workflow-test-password"
	user, err := identities.Bootstrap(t.Context(), iam.BootstrapInput{Email: email, DisplayName: "Workflow Test", Password: password, OrganizationName: "Flow Demo", OrganizationSlug: "flow-demo"})
	if err != nil {
		t.Fatal(err)
	}
	principal, err := identities.ResolveActivePrincipal(t.Context(), user.ID)
	if err != nil || len(principal.WorkspaceIDs) == 0 {
		t.Fatal("missing test workspace", err)
	}
	for i, action := range []string{"complete-setup", "dismiss-tour"} {
		if _, err = identities.SaveAccountOnboarding(t.Context(), principal, iam.SaveAccountOnboardingInput{Action: action, ExpectedRevision: uint64(i)}); err != nil {
			t.Fatal(err)
		}
	}
	client := server.Client()
	client.Jar, err = cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	f := &publishedFlowFixture{server: server, workspace: principal.WorkspaceIDs[0], client: client}
	f.request(t, "/auth/login", map[string]any{"email": email, "password": password})
	f.request(t, "/api/v1/llm-gateway/save", map[string]any{"expectedRevision": 0, "gateway": map[string]any{
		"id": "local", "name": "Local Fake", "baseUrl": "https://model.invalid", "protocols": []string{"anthropic-messages"}, "revision": 0,
		"models": []any{map[string]any{"logicalName": "fake-model", "providerId": "local", "modelId": "fake-model", "protocol": "anthropic-messages", "contextWindowTokens": 128000, "maxOutputTokens": 8192, "pricing": map[string]int{"inputUsdPerMillion": 1, "outputUsdPerMillion": 2}}},
	}})
	f.request(t, "/api/v1/platform-llm-credential/set", map[string]any{"gatewayId": "local", "apiKey": "test-credential", "expectedRevision": 0})
	return f
}

func (f *publishedFlowFixture) request(t *testing.T, path string, body map[string]any) map[string]any {
	t.Helper()
	method := http.MethodGet
	var data []byte
	var err error
	if body != nil {
		method = http.MethodPost
		data, err = json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
	}
	req, err := http.NewRequestWithContext(t.Context(), method, f.server.URL+path, bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	f.key++
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", f.server.URL)
	req.Header.Set("Idempotency-Key", fmt.Sprintf("workflow-integration-%08d", f.key))
	resp, err := f.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode/100 != 2 {
		t.Fatalf("%s %s: %d %s %v", method, path, resp.StatusCode, raw, err)
	}
	var envelope struct {
		Data json.RawMessage `json:"data"`
	}
	if len(raw) == 0 {
		return nil
	}
	if err = json.Unmarshal(raw, &envelope); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	var result map[string]any
	if len(envelope.Data) > 0 && envelope.Data[0] == '{' {
		if err = json.Unmarshal(envelope.Data, &result); err != nil {
			t.Fatal(err)
		}
	}
	return result
}

func (f *publishedFlowFixture) publish(t *testing.T, agent map[string]any) map[string]any {
	t.Helper()
	base := "/api/v1/autopilot/agents/" + agent["id"].(string)
	preview := f.request(t, base+"/publish-preview", map[string]any{"workspaceId": f.workspace})
	if preview["automationAvailable"] != true {
		t.Fatalf("unavailable preview: %+v", preview)
	}
	return f.request(t, base+"/publish", map[string]any{"workspaceId": f.workspace, "expectedDraftRevision": preview["draftRevision"], "previewDigest": preview["previewDigest"]})
}

func (f *publishedFlowFixture) wait(t *testing.T, run map[string]any, want string) {
	t.Helper()
	path := "/api/v1/cowork/run-get?workspaceId=" + url.QueryEscape(f.workspace) + "&runId=" + url.QueryEscape(run["id"].(string))
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		run = f.request(t, path, nil)
		if run["status"] == "succeeded" {
			nodes := run["nodes"].([]any)
			out := nodes[1].(map[string]any)["output"].(map[string]any)["result"]
			if out != want {
				t.Fatalf("unexpected second output %q, want %q", out, want)
			}
			return
		}
		if run["status"] == "failed" {
			break
		}
		time.Sleep(80 * time.Millisecond)
	}
	t.Fatalf("run did not complete: %+v", run)
}

func TestPublishedAgentWorkflowHTTP(t *testing.T) {
	f := newPublishedFlowFixture(t)
	ws := f.workspace
	employee := f.request(t, "/api/v1/employees/save", map[string]any{"workspaceId": ws, "expectedRevision": 0, "displayName": "Java Reviewer", "configuration": map[string]any{"instructions": "Review rules", "defaultModel": map[string]string{"gatewayId": "local", "model": "fake-model"}}})
	source := map[string]any{"workspaceId": ws, "employeeId": employee["employeeId"]}
	preview := f.request(t, "/api/v1/autopilot/agents/employee-import/preview", source)
	source["slug"] = "reviewer"
	source["revision"], source["configurationDigest"] = preview["revision"], preview["configurationDigest"]
	source["fields"] = []string{"name", "instructions", "model"}
	review := f.request(t, "/api/v1/autopilot/agents/employee-import/apply", source)
	v1 := f.publish(t, review)
	summary := f.request(t, "/api/v1/autopilot/agents", map[string]any{"workspaceId": ws, "agent": map[string]any{"name": "Summary", "slug": "summary", "sourceMode": "direct", "instructions": "Write report", "model": "local::fake-model"}})
	v2 := f.publish(t, summary)
	step := func(id, task string, version map[string]any) map[string]any {
		return map[string]any{"id": id, "name": id, "task": task, "managedAgentRef": map[string]any{"agentId": version["agentId"], "version": version["version"]}, "timeout": "30s", "retries": "0", "outputs": []any{}}
	}
	reviewNode := step("review", "Review {{{input.pr}}}", v1)
	reviewNode["inputs"] = []any{map[string]any{"name": "pr", "type": "string", "required": true, "source": "task:pr"}}
	summaryNode := step("summary", "Summarize {{{input.report}}}", v2)
	summaryNode["inputs"] = []any{map[string]any{"name": "report", "type": "string", "required": true, "source": "worknode:review:result"}}
	def := map[string]any{"workspaceId": ws, "id": "review-flow", "name": "Review and summarize", "executionClass": "job", "activation": "manual", "revision": 0, "authoringVersion": 2,
		"workGraph": map[string]any{"workNodes": []any{reviewNode, summaryNode}, "edges": []any{map[string]string{"source": "review", "target": "summary"}}}}
	save := map[string]any{"workspaceId": ws, "definition": def, "expectedRevision": 0, "draftOnly": true}
	saved := f.request(t, "/api/v1/cowork/definition-save", save)
	run := map[string]any{"workspaceId": ws, "definitionId": def["id"], "inputs": map[string]string{"pr": "PR-42"}}
	const want = "Write report / Summarize Review rules / Review PR-42"
	f.wait(t, f.request(t, "/api/v1/cowork/run-trial", run), want)
	save["draftOnly"] = false
	save["expectedRevision"], def["revision"] = saved["revision"], saved["revision"]
	current := f.request(t, "/api/v1/cowork/definition-save", save)
	raw, _ := json.Marshal(current)
	if strings.Contains(string(raw), "Review rules") {
		t.Fatal("author view contains system prompt")
	}
	run["revision"] = current["publishedRevision"]
	summary = f.request(t, "/api/v1/autopilot/agents/"+summary["id"].(string)+"?workspaceId="+url.QueryEscape(ws), nil)
	summary["instructions"] = "Short report"
	next := f.request(t, "/api/v1/autopilot/agents", map[string]any{"workspaceId": ws, "agent": summary, "expectedRevision": summary["revision"]})
	updated := f.publish(t, next)
	f.wait(t, f.request(t, "/api/v1/cowork/run-create", run), want)
	summaryNode["managedAgentRef"] = map[string]any{"agentId": summary["id"], "version": updated["version"]}
	save["expectedRevision"], def["revision"] = current["revision"], current["revision"]
	upgraded := f.request(t, "/api/v1/cowork/definition-save", save)
	run["revision"] = upgraded["publishedRevision"]
	f.wait(t, f.request(t, "/api/v1/cowork/run-create", run), "Short report / Summarize Review rules / Review PR-42")
}
