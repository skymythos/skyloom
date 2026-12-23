package operation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/idempotency"
	idempotencytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/idempotencytest"
)

type invocationPrincipals struct{ values map[string]iam.Principal }

func (p *invocationPrincipals) ResolveActivePrincipal(_ context.Context, id string) (iam.Principal, error) {
	value, ok := p.values[id]
	if !ok {
		return iam.Principal{}, errors.New("inactive")
	}
	return value, nil
}
func fixtureCatalog(t *testing.T) *Catalog {
	t.Helper()
	catalog, err := newCatalog([]byte(`{"components":{"schemas":{}},"operations":[{"operationId":"write","method":"POST","path":"/api/v1/test/write","executable":true,"requestRequired":true,"requestSchema":{"type":"object","required":["name"],"properties":{"name":{"type":"string"},"apiKey":{"type":"string"}},"additionalProperties":false}},{"operationId":"read","method":"GET","readOnly":true,"path":"/api/v1/test/read","executable":true},{"operationId":"file","method":"GET","readOnly":true,"path":"/api/v1/test/file","executable":false,"protocolLimitation":"non_json_response_protocol"},{"operationId":"postRead","method":"POST","readOnly":true,"path":"/api/v1/test/post-read","executable":true,"requestRequired":true,"requestSchema":{"type":"object","required":["name"],"properties":{"name":{"type":"string"},"apiKey":{"type":"string"}},"additionalProperties":false}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}
func fixtureInvoker(t *testing.T, handler http.Handler) (*Invoker, *invocationPrincipals) {
	t.Helper()
	p := &invocationPrincipals{map[string]iam.Principal{"a": {SubjectID: "a", Status: iam.UserActive, PlatformRole: iam.PlatformRoleMember}}}
	invoker, err := NewInvoker(fixtureCatalog(t), handler, p, idempotencytest.NewMemoryStore(), func(ctx context.Context, id string) context.Context { return iam.WithPrincipal(ctx, p.values[id]) })
	if err != nil {
		t.Fatal(err)
	}
	return invoker, p
}
func resultStatus(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var value struct {
		Status string `json:"status"`
	}
	if json.Unmarshal(raw, &value) != nil {
		t.Fatal(string(raw))
	}
	return value.Status
}

func TestInvocationIdempotencyAndRevocation(t *testing.T) {
	calls := 0
	invoker, p := fixtureInvoker(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"created-resource","privateText":"created-private-resource"}`))
	}))
	body := json.RawMessage(`{"name":"one"}`)
	first, _ := invoker.Invoke(t.Context(), "a", "event-1", "write", nil, body)
	repeated, _ := invoker.Invoke(t.Context(), "a", "event-1", "write", nil, body)
	conflict, _ := invoker.Invoke(t.Context(), "a", "event-1", "write", nil, json.RawMessage(`{"name":"two"}`))
	if resultStatus(t, first) != "completed" || resultStatus(t, repeated) != "completed" || resultStatus(t, conflict) != "conflict" || calls != 1 {
		t.Fatalf("first=%s repeated=%s conflict=%s calls=%d", first, repeated, conflict, calls)
	}
	if strings.Contains(string(first), "created-private-resource") || strings.Contains(string(repeated), "created-private-resource") || !strings.Contains(string(first), `"resourceIds":{"id":"created-resource"}`) || !strings.Contains(string(repeated), `"replayed":true`) {
		t.Fatalf("replay exposed stale data: %s", repeated)
	}
	current := p.values["a"]
	current.PlatformRole = iam.PlatformRoleAdmin
	p.values["a"] = current
	changed, _ := invoker.Invoke(t.Context(), "a", "event-1", "write", nil, body)
	if resultStatus(t, changed) != "conflict" || calls != 1 {
		t.Fatalf("changed authorization=%s calls=%d", changed, calls)
	}
	delete(p.values, "a")
	revoked, _ := invoker.Invoke(t.Context(), "a", "event-1", "write", nil, body)
	if resultStatus(t, revoked) != "forbidden" || calls != 1 {
		t.Fatalf("revoked=%s calls=%d", revoked, calls)
	}
}
func TestInvocationUnknownDoesNotRepeatMutation(t *testing.T) {
	for _, content := range []string{"failure", "non-json", "overflow"} {
		t.Run(content, func(t *testing.T) {
			calls := 0
			invoker, _ := fixtureInvoker(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				switch content {
				case "failure":
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(503)
					_, _ = w.Write([]byte(`{"error":"unknown"}`))
				case "non-json":
					w.Header().Set("Content-Type", "text/html")
					_, _ = w.Write([]byte("<html>private</html>"))
				case "overflow":
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"huge":"` + strings.Repeat("x", maxInvocationResponse) + `"}`))
				}
			}))
			first, _ := invoker.Invoke(t.Context(), "a", "event-unknown", "write", nil, json.RawMessage(`{"name":"one"}`))
			retry, _ := invoker.Invoke(t.Context(), "a", "event-unknown", "write", nil, json.RawMessage(`{"name":"one"}`))
			if resultStatus(t, first) != "unknown" || resultStatus(t, retry) != "unknown" || calls != 1 {
				t.Fatalf("first=%s retry=%s calls=%d", first, retry, calls)
			}
		})
	}
}
func TestInvocationFiltersSecretsAndRejectsArbitraryTargets(t *testing.T) {
	calls := 0
	invoker, _ := fixtureInvoker(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Host != "" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Fatal("outbound credentials or host")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"apiKey":"upstream-secret","nested":{"initialPassword":"initial-password","access_token":"token-secret"},"message":"echo input-secret","url":"https://example.test/?signature=signed-secret","id":"resource"}`))
	}))
	raw, _ := invoker.Invoke(t.Context(), "a", "event-1", "postRead", nil, json.RawMessage(`{"name":"one","apiKey":"input-secret"}`))
	if !strings.Contains(string(raw), `"id":"resource"`) {
		t.Fatalf("read projection lost nonsensitive result: %s", raw)
	}
	for _, secret := range []string{"upstream-secret", "initial-password", "token-secret", "input-secret", "signed-secret"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("secret %s leaked: %s", secret, raw)
		}
	}
	for _, id := range []string{"https://evil.test/api", "file", "missing"} {
		result, _ := invoker.Invoke(t.Context(), "a", "event-2", id, nil, nil)
		if resultStatus(t, result) == "completed" {
			t.Fatalf("arbitrary target allowed: %s", result)
		}
	}
	result, _ := invoker.Invoke(t.Context(), "a", "event-3", "read", map[string]any{"Authorization": "Bearer admin"}, nil)
	if resultStatus(t, result) != "invalid_request" || calls != 1 {
		t.Fatalf("header override=%s calls=%d", result, calls)
	}
}

// POST 查询跨查询词、翻页和原参数重查均进入真实授权入口；不能因同一消息键
// 回放第一次读取的结果，也不能被内层通用 HTTP 幂等缓存绕过对象权限。
func TestInvocationReadOnlyPOSTQueriesAndPagesReauthorize(t *testing.T) {
	catalog, err := NewCatalog()
	if err != nil {
		t.Fatal(err)
	}
	principals := &invocationPrincipals{values: map[string]iam.Principal{"a": {SubjectID: "a", Status: iam.UserActive, WorkspaceIDs: []string{"workspace-a"}}}}
	calls := 0
	keys := map[string]bool{}
	endpoint := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		key := r.Header.Get("Idempotency-Key")
		if key == "" || keys[key] {
			t.Fatalf("query protocol key absent or reused: %q", key)
		}
		keys[key] = true
		principal, _ := iam.PrincipalFromContext(r.Context())
		w.Header().Set("Content-Type", "application/json")
		if !principal.CanAccessWorkspace("workspace-a") {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"code":"auth.forbidden"}`))
			return
		}
		raw, readErr := io.ReadAll(r.Body)
		if readErr != nil {
			t.Fatal(readErr)
		}
		var request any
		if json.Unmarshal(raw, &request) != nil {
			t.Fatalf("body=%s", raw)
		}
		if err := json.NewEncoder(w).Encode(map[string]any{"requested": request, "principal": principal.SubjectID}); err != nil {
			t.Fatal(err)
		}
	})
	// 与实际生产一样，身份入口后的通用 middleware 有自己的响应缓存。
	handler := idempotency.Middleware(idempotencytest.NewMemoryStore(), endpoint)
	invoker, err := NewInvoker(catalog, handler, principals, idempotencytest.NewMemoryStore(), func(ctx context.Context, id string) context.Context {
		return iam.WithPrincipal(ctx, principals.values[id])
	})
	if err != nil {
		t.Fatal(err)
	}
	requests := []struct{ id, body string }{
		{"knowledgeBaseSearch", `{"query":"alpha","page":1,"size":2}`},
		{"knowledgeBaseSearch", `{"query":"beta","page":1,"size":2}`},
		{"knowledgeBaseSearch", `{"query":"beta","page":2,"size":2}`},
		{"knowledgeBaseSearch", `{"query":"beta","page":2,"size":2}`},
		{"marketplaceMcpPreview", `{"workspaceId":"workspace-a","source":{"type":"remote_mcp","url":"https://first.example/mcp","auth":{"type":"none"}}}`},
		{"marketplaceMcpPreview", `{"workspaceId":"workspace-a","source":{"type":"remote_mcp","url":"https://second.example/mcp","auth":{"type":"none"}}}`},
	}
	for index, request := range requests {
		raw, err := invoker.Invoke(t.Context(), "a", "same-message", request.id, nil, json.RawMessage(request.body))
		if err != nil || resultStatus(t, raw) != "completed" || !strings.Contains(string(raw), `"readOnly":true`) || strings.Contains(string(raw), `"receipt"`) || strings.Contains(string(raw), `"replayed"`) {
			t.Fatalf("request %d=%s err=%v", index, raw, err)
		}
		var result struct {
			Data struct {
				Requested any `json:"requested"`
			} `json:"data"`
		}
		if json.Unmarshal(raw, &result) != nil {
			t.Fatal(string(raw))
		}
		var expected any
		_ = json.Unmarshal([]byte(request.body), &expected)
		if fmt.Sprint(result.Data.Requested) != fmt.Sprint(expected) {
			t.Fatalf("query %d reused a different result: %s", index, raw)
		}
	}
	if calls != len(requests) {
		t.Fatalf("calls=%d want=%d", calls, len(requests))
	}
	principal := principals.values["a"]
	principal.WorkspaceIDs = nil
	principals.values["a"] = principal
	revoked, _ := invoker.Invoke(t.Context(), "a", "same-message", requests[0].id, nil, json.RawMessage(requests[0].body))
	if resultStatus(t, revoked) != "rejected" || !strings.Contains(string(revoked), `"readOnly":true`) || calls != len(requests)+1 {
		t.Fatalf("object revocation=%s calls=%d", revoked, calls)
	}
	delete(principals.values, "a")
	inactive, _ := invoker.Invoke(t.Context(), "a", "same-message", requests[0].id, nil, json.RawMessage(requests[0].body))
	if resultStatus(t, inactive) != "forbidden" || !strings.Contains(string(inactive), `"readOnly":true`) || calls != len(requests)+1 {
		t.Fatalf("user revocation=%s calls=%d", inactive, calls)
	}
}

func TestMutationReceiptOmitsPrivatePayloadOnFirstResponse(t *testing.T) {
	invoker, _ := fixtureInvoker(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":"ok","data":{"id":"created-id","taskId":"task-1","title":"private-title","text":"private-body","members":[{"id":"other-user","email":"private-email"}],"apiKey":"secret-key"}}`))
	}))
	raw, _ := invoker.Invoke(t.Context(), "a", "create-command", "write", nil, json.RawMessage(`{"name":"one"}`))
	for _, private := range []string{"private-title", "private-body", "other-user", "private-email", "secret-key"} {
		if strings.Contains(string(raw), private) {
			t.Fatalf("mutation exposed resource payload %s: %s", private, raw)
		}
	}
	for _, expected := range []string{`"readOnly":false`, `"receipt":`, `"resultOmitted":true`, `"resourceIds":{"id":"created-id","taskId":"task-1"}`} {
		if !strings.Contains(string(raw), expected) {
			t.Fatalf("missing receipt %s: %s", expected, raw)
		}
	}
}

func TestInvocationCancellationAfterWriteKeepsCommandPending(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	invoker, _ := fixtureInvoker(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		// 业务写已发生，但调用者在响应确认前取消；不能以新尝试重复执行。
		cancel()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"created-id"}`))
	}))
	input := json.RawMessage(`{"name":"one"}`)
	first, _ := invoker.Invoke(ctx, "a", "canceled-command", "write", nil, input)
	retry, _ := invoker.Invoke(t.Context(), "a", "canceled-command", "write", nil, input)
	if resultStatus(t, first) != "unknown" || resultStatus(t, retry) != "unknown" || calls != 1 {
		t.Fatalf("first=%s retry=%s calls=%d", first, retry, calls)
	}
}
