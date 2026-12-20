package a2aclient

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type credentialResolverFunc func(context.Context, identity.Principal, collaboration.AgentLock) (Credential, error)

func (resolve credentialResolverFunc) ResolveAgentCredential(ctx context.Context, principal identity.Principal, lock collaboration.AgentLock) (Credential, error) {
	return resolve(ctx, principal, lock)
}

func TestJSONRPCInvocationUsesA2AV1AndFrozenRelease(t *testing.T) {
	var received map[string]any
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/rpc" || r.Header.Get("A2A-Version") != "1.0" || r.Header.Get("Authorization") != "Bearer runtime-secret" {
			t.Fatalf("request = %s %s headers=%v", r.Method, r.URL.Path, r.Header)
		}
		if err := json.NewDecoder(r.Body).Decode(&received); err != nil {
			t.Fatal(err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":"invoke-a","result":{"task":{"id":"task-a","contextId":"context-a","status":{"state":"TASK_STATE_COMPLETED","message":{"role":"ROLE_AGENT","parts":[{"text":"No breaking changes."}]}}}}}`))
	}))
	defer server.Close()
	client, err := New(server.Client(), credentialResolverFunc(func(_ context.Context, _ identity.Principal, lock collaboration.AgentLock) (Credential, error) {
		if lock.ReleaseID != "release-a" {
			t.Fatalf("lock = %#v", lock)
		}
		return Credential{Authorization: "Bearer runtime-secret"}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	output, err := client.Invoke(t.Context(), identity.Principal{SubjectID: "user-a"}, collaboration.AgentLock{ReleaseID: "release-a", ReleaseDigest: "digest-a", InterfaceURL: server.URL + "/rpc", ProtocolBinding: "JSONRPC", ProtocolVersion: "1.0"}, collaboration.InvokeInput{InvocationID: "invoke-a", Instruction: "review", Memory: &collaboration.FrozenMemory{Text: "prefer concise"}})
	if err != nil {
		t.Fatal(err)
	}
	if output.Text != "No breaking changes." || output.Status != collaboration.SessionReady || output.RemoteTaskID != "task-a" || output.RemoteContextID != "context-a" {
		t.Fatalf("output = %#v", output)
	}
	if received["method"] != "SendMessage" {
		t.Fatalf("request = %#v", received)
	}
	params := received["params"].(map[string]any)
	message := params["message"].(map[string]any)
	metadata := message["metadata"].(map[string]any)["fusion"].(map[string]any)
	if metadata["memorySummary"] != "prefer concise" || metadata["agentReleaseId"] != "release-a" {
		t.Fatalf("metadata = %#v", metadata)
	}
}

func TestJSONRPCStreamingCollectsSSEAndInputRequired(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"jsonrpc\":\"2.0\",\"id\":\"invoke\",\"result\":{\"task\":{\"id\":\"task\",\"contextId\":\"context\",\"status\":{\"state\":\"TASK_STATE_WORKING\"}}}}\n\n"))
		_, _ = w.Write([]byte("data: {\"jsonrpc\":\"2.0\",\"id\":\"invoke\",\"result\":{\"statusUpdate\":{\"taskId\":\"task\",\"contextId\":\"context\",\"status\":{\"state\":\"TASK_STATE_INPUT_REQUIRED\",\"message\":{\"parts\":[{\"text\":\"Which API version?\"}]}}}}}\n\n"))
	}))
	defer server.Close()
	client, _ := New(server.Client(), AnonymousCredentialResolver{})
	output, err := client.Invoke(t.Context(), identity.Principal{SubjectID: "user-a"}, collaboration.AgentLock{InterfaceURL: server.URL + "/rpc", ProtocolBinding: "JSONRPC", ProtocolVersion: "1.0", Streaming: true}, collaboration.InvokeInput{InvocationID: "invoke", Instruction: "review"})
	if err != nil {
		t.Fatal(err)
	}
	if output.Status != collaboration.SessionInputRequired || output.Text != "Which API version?" || output.RemoteTaskID != "task" {
		t.Fatalf("output = %#v", output)
	}
}

func TestHTTPJSONUsesTenantOperationPathAndRejectsCredentialHeaderInjection(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/a2a/tenant-a/message:send" {
			t.Fatalf("path = %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"message":{"role":"ROLE_AGENT","contextId":"context","parts":[{"text":"done"}]}}`))
	}))
	defer server.Close()
	client, _ := New(server.Client(), AnonymousCredentialResolver{})
	output, err := client.Invoke(t.Context(), identity.Principal{SubjectID: "user"}, collaboration.AgentLock{InterfaceURL: server.URL + "/a2a", ProtocolBinding: "HTTP+JSON", ProtocolVersion: "1.0", Tenant: "tenant-a"}, collaboration.InvokeInput{InvocationID: "invoke", Instruction: "do"})
	if err != nil || output.Text != "done" {
		t.Fatalf("output=%#v err=%v", output, err)
	}

	bad, _ := New(server.Client(), credentialResolverFunc(func(context.Context, identity.Principal, collaboration.AgentLock) (Credential, error) {
		return Credential{Headers: map[string]string{"X-Key": "secret\r\nX-Leak: yes"}}, nil
	}))
	if _, err = bad.Invoke(t.Context(), identity.Principal{SubjectID: "user"}, collaboration.AgentLock{InterfaceURL: server.URL + "/a2a", ProtocolBinding: "HTTP+JSON", ProtocolVersion: "1.0"}, collaboration.InvokeInput{InvocationID: "invoke", Instruction: "do"}); err == nil {
		t.Fatal("credential header injection was accepted")
	}
}

func TestFrozenConfigurationReachesLockedAgentAsHeadersOnly(t *testing.T) {
	var called bool
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		if r.Header.Get("Authorization") != "Bearer environment-value" || r.Header.Get("X-Agent-Key") != "asset-value" {
			t.Error("runtime configuration headers missing")
		}
		var request map[string]any
		if json.NewDecoder(r.Body).Decode(&request) != nil {
			t.Fatal("invalid request")
		}
		encoded, _ := json.Marshal(request)
		if strings.Contains(string(encoded), "environment-value") || strings.Contains(string(encoded), "asset-value") {
			t.Error("credentials entered agent prompt or metadata")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": "configured", "result": map[string]any{"message": map[string]any{"messageId": "answer", "role": "ROLE_AGENT", "parts": []map[string]string{{"text": "done"}}}}})
	}))
	defer server.Close()
	client, _ := New(server.Client(), AnonymousCredentialResolver{})
	_, err := client.Invoke(t.Context(), identity.Principal{SubjectID: "user"}, collaboration.AgentLock{InterfaceURL: server.URL, ProtocolBinding: "JSONRPC", ProtocolVersion: "1.0", SecurityRequirements: []json.RawMessage{json.RawMessage(`{"bearer":[]}`)}}, collaboration.InvokeInput{InvocationID: "configured", Instruction: "execute", Configuration: json.RawMessage(`{"authorization":"Bearer environment-value","headers":{"X-Agent-Key":"asset-value"}}`)})
	if err != nil || !called {
		t.Fatalf("configured invocation: %v", err)
	}
}
