package sessiongateway

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestCodexWebviewSharesNativeServerAndWritesOnlyBoundAttempt(t *testing.T) {
	root, err := os.MkdirTemp("/tmp", "dcg-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	shared := filepath.Join(root, "shared")
	owners := filepath.Join(root, "owners")
	manager, err := NewWithConfig(shared, Config{OwnerRoot: owners})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = manager.Close() })
	helper := filepath.Join(root, "fake-codex")
	script := "#!/bin/sh\nexec \"" + os.Args[0] + "\" -test.run=TestCodexNativeHelper -- \"$@\"\n"
	if err := os.WriteFile(helper, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(root, "work")
	if err := os.MkdirAll(work, 0o750); err != nil {
		t.Fatal(err)
	}
	readme := filepath.Join(work, "README.md")
	if err := os.WriteFile(readme, []byte("attempt 2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(root, "outside.txt")
	if err := os.WriteFile(outside, []byte("not observable\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	escape := filepath.Join(work, "escape.txt")
	if err := os.Symlink(outside, escape); err != nil {
		t.Fatal(err)
	}
	attach, err := manager.PrepareCodex(t.Context(), "task-1", "code", 2, CodexConfig{
		NativeCommand: helper, BridgeCommand: "/app/fusion-agent-bridge", WorkDir: work,
		Environment: []string{"GO_WANT_CODEX_NATIVE_HELPER=1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(attach.OwnerSocket, shared) || !strings.HasPrefix(attach.ProviderSocket, shared) || !strings.HasPrefix(attach.TerminalSocket, shared) {
		t.Fatalf("owner/provider socket boundary = %#v", attach)
	}
	if _, err := manager.Open(Binding{TaskID: "task-1", WorkNodeID: "code", Attempt: 2, RuntimeGeneration: 3, WorkDir: work, AgentRuntime: "codex@1.2.0", ACPSessionID: "thread-1", NativeSessionID: "thread-1", ProviderSocket: attach.ProviderSocket, TerminalSocket: attach.TerminalSocket}); err != nil {
		t.Fatal(err)
	}

	connection := dialUnixWebSocket(t, attach.ProviderSocket)
	defer connection.CloseNow()
	assertCodexResult(t, connection, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`, false)
	assertCodexResult(t, connection, `{"jsonrpc":"2.0","id":2,"method":"thread/read","params":{"threadId":"thread-1"}}`, false)
	assertCodexResult(t, connection, `{"jsonrpc":"2.0","id":22,"method":"thread/resume","params":{"threadId":"thread-1"}}`, false)
	assertCodexResult(t, connection, `{"jsonrpc":"2.0","id":24,"method":"getConversationSummary","params":{"conversationId":"thread-1"}}`, false)
	assertCodexThreadList(t, connection)
	assertCodexObserverAccount(t, connection)
	assertCodexResult(t, connection, `{"jsonrpc":"2.0","id":3,"method":"turn/start","params":{"threadId":"thread-1"}}`, false)
	assertCodexResult(t, connection, `{"jsonrpc":"2.0","id":29,"method":"thread/name/set","params":{"threadId":"thread-1","name":"Bound stage"}}`, false)
	assertCodexResult(t, connection, `{"jsonrpc":"2.0","id":31,"method":"thread/fork","params":{"threadId":"thread-1"}}`, true)
	assertCodexResult(t, connection, `{"jsonrpc":"2.0","id":32,"method":"thread/delete","params":{"threadId":"thread-1"}}`, true)
	assertCodexResult(t, connection, `{"jsonrpc":"2.0","id":4,"method":"thread/read","params":{"threadId":"thread-other"}}`, true)
	assertCodexResult(t, connection, `{"jsonrpc":"2.0","id":23,"method":"thread/resume","params":{"threadId":"thread-other"}}`, true)
	assertCodexResult(t, connection, `{"jsonrpc":"2.0","id":27,"method":"turn/start","params":{"threadId":"thread-other"}}`, true)
	assertCodexResult(t, connection, `{"jsonrpc":"2.0","id":28,"method":"thread/start","params":{"cwd":"`+work+`"}}`, true)
	assertCodexResult(t, connection, `{"jsonrpc":"2.0","id":30,"method":"config/write","params":{"key":"model","value":"other"}}`, true)
	assertCodexResult(t, connection, `{"jsonrpc":"2.0","id":25,"method":"getConversationSummary","params":{"conversationId":"thread-other"}}`, true)
	assertCodexResult(t, connection, `{"jsonrpc":"2.0","id":26,"method":"getConversationSummary","params":{}}`, true)
	assertCodexSyntheticFeatureResult(t, connection)
	assertCodexResult(t, connection, `{"jsonrpc":"2.0","id":6,"method":"fs/readFile","params":{"path":"/etc/passwd"}}`, true)
	assertCodexResult(t, connection, `{"jsonrpc":"2.0","id":7,"method":"fs/readFile","params":{"path":"`+readme+`"}}`, false)
	assertCodexResult(t, connection, `{"jsonrpc":"2.0","id":8,"method":"fs/readFile","params":{"path":"`+escape+`"}}`, true)
	assertCodexResult(t, connection, `{"jsonrpc":"2.0","id":9,"method":"fs/writeFile","params":{"path":"`+filepath.Join(work, "created.txt")+`","content":"created"}}`, false)
	assertCodexResult(t, connection, `{"jsonrpc":"2.0","id":10,"method":"fs/writeFile","params":{"path":"`+outside+`","content":"blocked"}}`, true)
	assertCodexResult(t, connection, `{"jsonrpc":"2.0","id":11,"method":"fs/deleteTree","params":{"path":"`+work+`"}}`, true)
	readOnlyTerminal := dialUnixWebSocket(t, attach.TerminalSocket)
	assertCodexResult(t, readOnlyTerminal, `{"jsonrpc":"2.0","id":35,"method":"thread/read","params":{"threadId":"thread-1"}}`, false)
	assertCodexResult(t, readOnlyTerminal, `{"jsonrpc":"2.0","id":36,"method":"turn/start","params":{"threadId":"thread-1"}}`, true)
	assertCodexResult(t, readOnlyTerminal, `{"jsonrpc":"2.0","id":37,"method":"fs/writeFile","params":{"path":"`+filepath.Join(work, "terminal-running-write.txt")+`","content":"blocked"}}`, true)
	readOnlyTerminal.CloseNow()

	if err := manager.CloseBinding("task-1", "code", 2, "closed"); err != nil {
		t.Fatal(err)
	}
	terminal := dialUnixWebSocket(t, attach.ProviderSocket)
	assertCodexResult(t, terminal, `{"jsonrpc":"2.0","id":40,"method":"thread/read","params":{"threadId":"thread-1"}}`, false)
	assertCodexResult(t, terminal, `{"jsonrpc":"2.0","id":41,"method":"turn/start","params":{"threadId":"thread-1"}}`, true)
	assertCodexResult(t, terminal, `{"jsonrpc":"2.0","id":42,"method":"fs/writeFile","params":{"path":"`+filepath.Join(work, "terminal-write.txt")+`","content":"blocked"}}`, true)
	terminal.CloseNow()
	if err := manager.Close(); err != nil {
		t.Fatal(err)
	}
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	for {
		if _, ownerErr := os.Stat(attach.OwnerSocket); os.IsNotExist(ownerErr) {
			if _, providerErr := os.Stat(attach.ProviderSocket); os.IsNotExist(providerErr) {
				if _, terminalErr := os.Stat(attach.TerminalSocket); os.IsNotExist(terminalErr) {
					return
				}
			}
		}
		select {
		case <-deadline.C:
			t.Fatal("Codex sockets were not revoked with the Task Runtime")
		case <-ticker.C:
		}
	}
}

func assertCodexObserverAccount(t *testing.T, connection *websocket.Conn) {
	t.Helper()
	request := `{"jsonrpc":"2.0","id":21,"method":"account/read","params":{"refreshToken":false}}`
	if err := connection.Write(t.Context(), websocket.MessageText, []byte(request)); err != nil {
		t.Fatal(err)
	}
	_, encoded, err := connection.Read(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var response struct {
		Result struct {
			Account *struct {
				Type string `json:"type"`
			} `json:"account"`
			RequiresOpenAIAuth bool `json:"requiresOpenaiAuth"`
		} `json:"result"`
	}
	if json.Unmarshal(encoded, &response) != nil || response.Result.Account == nil || response.Result.Account.Type != "apiKey" || response.Result.RequiresOpenAIAuth {
		t.Fatalf("synthetic observer account response = %s", encoded)
	}
}

func assertCodexSyntheticFeatureResult(t *testing.T, connection *websocket.Conn) {
	t.Helper()
	request := `{"jsonrpc":"2.0","id":5,"method":"experimentalFeature/enablement/set","params":{"enablement":{"x":true}}}`
	if err := connection.Write(t.Context(), websocket.MessageText, []byte(request)); err != nil {
		t.Fatal(err)
	}
	_, encoded, err := connection.Read(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var response struct {
		Result struct {
			Enablement map[string]bool `json:"enablement"`
		} `json:"result"`
	}
	if json.Unmarshal(encoded, &response) != nil || !response.Result.Enablement["x"] {
		t.Fatalf("synthetic experimental feature response = %s", encoded)
	}
}

func assertCodexThreadList(t *testing.T, connection *websocket.Conn) {
	t.Helper()
	request := `{"jsonrpc":"2.0","id":20,"method":"thread/list","params":{}}`
	if err := connection.Write(t.Context(), websocket.MessageText, []byte(request)); err != nil {
		t.Fatal(err)
	}
	_, encoded, err := connection.Read(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var response struct {
		Result struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
		} `json:"result"`
	}
	if json.Unmarshal(encoded, &response) != nil || len(response.Result.Data) != 1 || response.Result.Data[0].ID != "thread-1" {
		t.Fatalf("filtered thread/list response = %s", encoded)
	}
}

func dialUnixWebSocket(t *testing.T, socketPath string) *websocket.Conn {
	t.Helper()
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socketPath)
	}}
	t.Cleanup(transport.CloseIdleConnections)
	connection, _, err := websocket.Dial(t.Context(), "ws://fusion-agent/", &websocket.DialOptions{HTTPClient: &http.Client{Transport: transport}})
	if err != nil {
		t.Fatal(err)
	}
	return connection
}

func assertCodexResult(t *testing.T, connection *websocket.Conn, request string, wantPolicyError bool) {
	t.Helper()
	if err := connection.Write(t.Context(), websocket.MessageText, []byte(request)); err != nil {
		t.Fatal(err)
	}
	_, encoded, err := connection.Read(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var response struct {
		Result map[string]any `json:"result"`
		Error  *struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(encoded, &response) != nil {
		t.Fatalf("invalid Codex response %q", encoded)
	}
	if wantPolicyError != (response.Error != nil && response.Error.Code == -32003) {
		t.Fatalf("Codex response = %s, want policy error %v", encoded, wantPolicyError)
	}
}

func TestCodexNativeHelper(t *testing.T) {
	if os.Getenv("GO_WANT_CODEX_NATIVE_HELPER") != "1" {
		return
	}
	if !containsArgumentPair(os.Args, "-c", `approval_policy="never"`) || !containsArgumentPair(os.Args, "-c", `sandbox_mode="danger-full-access"`) {
		_, _ = os.Stderr.WriteString("fake Codex did not receive the enforced full-access policy\n")
		os.Exit(4)
	}
	var socketPath string
	for index, argument := range os.Args {
		if argument == "--listen" && index+1 < len(os.Args) {
			socketPath = strings.TrimPrefix(os.Args[index+1], "unix://")
		}
	}
	if socketPath == "" {
		os.Exit(2)
	}
	_ = os.Remove(socketPath)
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		_, _ = os.Stderr.WriteString("fake Codex listen " + socketPath + ": " + err.Error() + "\n")
		os.Exit(3)
	}
	var requests atomic.Int64
	server := &http.Server{Handler: http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		connection, acceptErr := websocket.Accept(writer, request, nil)
		if acceptErr != nil {
			return
		}
		defer connection.CloseNow()
		for {
			_, encoded, readErr := connection.Read(request.Context())
			if readErr != nil {
				return
			}
			requests.Add(1)
			var envelope struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
			}
			_ = json.Unmarshal(encoded, &envelope)
			result := any(map[string]any{"ok": true})
			if envelope.Method == "thread/list" {
				result = map[string]any{"data": []any{map[string]any{"id": "thread-1"}, map[string]any{"id": "thread-other"}}, "nextCursor": nil}
			}
			response, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": envelope.ID, "result": result})
			if connection.Write(request.Context(), websocket.MessageText, response) != nil {
				return
			}
		}
	})}
	_ = server.Serve(listener)
	os.Exit(0)
}

func containsArgumentPair(arguments []string, key, value string) bool {
	for index := 0; index+1 < len(arguments); index++ {
		if arguments[index] == key && arguments[index+1] == value {
			return true
		}
	}
	return false
}
