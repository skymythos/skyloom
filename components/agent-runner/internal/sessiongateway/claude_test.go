package sessiongateway

import (
	"bufio"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentbridge"
)

func TestClaudeObserverSharesOwnerStreamButCannotWriteOrCrossSession(t *testing.T) {
	root, err := os.MkdirTemp("/tmp", "fusion-claude-gateway-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	work := filepath.Join(root, "work")
	if err := os.MkdirAll(work, 0o750); err != nil {
		t.Fatal(err)
	}
	manager, err := NewWithConfig(filepath.Join(root, "shared"), Config{OwnerRoot: filepath.Join(root, "owners")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = manager.Close() })
	native := filepath.Join(root, "fake-claude")
	script := "#!/bin/sh\nexec \"" + os.Args[0] + "\" -test.run=TestClaudeNativeHelper -- \"$@\"\n"
	if err := os.WriteFile(native, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	attach, err := manager.PrepareClaude(t.Context(), "task-claude", "code", 3, ClaudeConfig{
		NativeCommand: native, BridgeCommand: "/app/fusion-agent-bridge", WorkDir: work,
		Environment: []string{"GO_WANT_CLAUDE_NATIVE_HELPER=1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(attach.OwnerSocket, filepath.Join(root, "shared")) || !strings.HasPrefix(attach.ProviderSocket, filepath.Join(root, "shared")) {
		t.Fatalf("owner/provider socket boundary = %#v", attach)
	}
	if _, err := manager.Open(Binding{TaskID: "task-claude", WorkNodeID: "code", Attempt: 3, RuntimeGeneration: 8, WorkDir: work, AgentRuntime: "claude@0.84.0", ACPSessionID: "session-claude", NativeSessionID: "session-claude", ProviderSocket: attach.ProviderSocket}); err != nil {
		t.Fatal(err)
	}

	ownerInput, ownerWriter := io.Pipe()
	ownerDone := make(chan error, 1)
	go func() {
		_, bridgeErr := agentbridge.BridgeClaudeStream(t.Context(), attach.OwnerSocket, "owner", "", work, []string{"--session-id", "session-claude", "--permission-mode", "manual"}, ownerInput, io.Discard, io.Discard)
		ownerDone <- bridgeErr
	}()
	if _, err := ownerWriter.Write([]byte(`{"type":"control_request","request_id":"owner-init","request":{"subtype":"initialize"}}` + "\n")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		manager.mu.RLock()
		endpoint := manager.providers[Key("task-claude", "code", 3)].(*claudeEndpoint)
		endpoint.mu.Lock()
		initialized := len(endpoint.initLine) > 0 && len(endpoint.initializeBody) > 0
		endpoint.mu.Unlock()
		manager.mu.RUnlock()
		if initialized {
			break
		}
		select {
		case ownerErr := <-ownerDone:
			t.Fatalf("Claude owner exited before native init: %v", ownerErr)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("Claude owner did not publish its native init frame")
		}
		select {
		case ownerErr := <-ownerDone:
			t.Fatalf("Claude owner exited before native init: %v", ownerErr)
		case <-time.After(10 * time.Millisecond):
		}
	}

	observerInput, observerWriter := io.Pipe()
	observerLines := make(chan string, 8)
	observerDone := make(chan error, 1)
	go func() {
		_, bridgeErr := agentbridge.BridgeClaudeStream(t.Context(), attach.ProviderSocket, "observer", "session-claude", work, nil, observerInput, channelWriter{lines: observerLines}, io.Discard)
		observerDone <- bridgeErr
	}()
	assertClaudeLine(t, observerLines, `"type":"system"`)
	if _, err := observerWriter.Write([]byte(`{"type":"control_request","request_id":"observer-init","request":{"subtype":"initialize"}}` + "\n")); err != nil {
		t.Fatal(err)
	}
	select {
	case line := <-observerLines:
		for _, fragment := range []string{`"request_id":"observer-init"`, `"models":[{"value":"claude-test"}]`} {
			if !strings.Contains(line, fragment) {
				t.Fatalf("Claude observer initialize response = %q, want %q", line, fragment)
			}
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Claude observer initialize response")
	}
	if _, err := ownerWriter.Write([]byte("owner-input\n")); err != nil {
		t.Fatal(err)
	}
	assertClaudeLine(t, observerLines, `"echo":"owner-input"`)

	replayInput, replayWriter := io.Pipe()
	replayLines := make(chan string, 8)
	replayDone := make(chan error, 1)
	go func() {
		_, bridgeErr := agentbridge.BridgeClaudeStream(t.Context(), attach.ProviderSocket, "observer", "session-claude", work, nil, replayInput, channelWriter{lines: replayLines}, io.Discard)
		replayDone <- bridgeErr
	}()
	assertClaudeLine(t, replayLines, `"type":"system"`)
	assertClaudeLine(t, replayLines, `"echo":"owner-input"`)

	if _, err := observerWriter.Write([]byte("observer-input-must-be-ignored\n")); err != nil {
		t.Fatal(err)
	}
	select {
	case line := <-observerLines:
		t.Fatalf("observer input reached native Claude: %s", line)
	case <-time.After(100 * time.Millisecond):
	}

	wrong, err := net.Dial("unix", attach.ProviderSocket)
	if err != nil {
		t.Fatal(err)
	}
	_ = json.NewEncoder(wrong).Encode(agentbridge.StreamHandshake{Version: agentbridge.StreamProtocolVersion, Role: "observer", SessionID: "another-session"})
	_ = wrong.SetReadDeadline(time.Now().Add(time.Second))
	if err := json.NewDecoder(wrong).Decode(&agentbridge.StreamFrame{}); err == nil {
		t.Fatal("cross-session Claude observer was accepted")
	}
	_ = wrong.Close()

	_ = ownerWriter.Close()
	select {
	case err := <-ownerDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Claude owner bridge did not receive native exit")
	}
	if err := manager.CloseBinding("task-claude", "code", 3, "closed"); err != nil {
		t.Fatal(err)
	}
	terminalInput, terminalWriter := io.Pipe()
	terminalLines := make(chan string, 8)
	terminalDone := make(chan error, 1)
	go func() {
		_, bridgeErr := agentbridge.BridgeClaudeStream(t.Context(), attach.ProviderSocket, "observer", "session-claude", work, nil, terminalInput, channelWriter{lines: terminalLines}, io.Discard)
		terminalDone <- bridgeErr
	}()
	assertClaudeLine(t, terminalLines, `"type":"system"`)
	assertClaudeLine(t, terminalLines, `"echo":"owner-input"`)
	_ = terminalWriter.Close()
	if err := manager.Close(); err != nil {
		t.Fatal(err)
	}
	_ = observerWriter.Close()
	_ = replayWriter.Close()
	select {
	case err := <-observerDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Claude observer was not revoked with Task Runtime")
	}
	select {
	case err := <-replayDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("replayed Claude observer was not revoked with Task Runtime")
	}
	select {
	case <-terminalDone:
	case <-time.After(2 * time.Second):
		t.Fatal("terminal Claude observer was not revoked with Task Runtime")
	}
	if _, err := os.Stat(attach.OwnerSocket); !os.IsNotExist(err) {
		t.Fatalf("Claude owner socket remains after Task Runtime close: %v", err)
	}
	if _, err := os.Stat(attach.ProviderSocket); !os.IsNotExist(err) {
		t.Fatalf("Claude observer socket remains after Task Runtime close: %v", err)
	}
}

func TestPrepareClaudeDuplicateKeepsOriginalSockets(t *testing.T) {
	root := shortTempDir(t)
	work := filepath.Join(root, "work")
	if err := os.MkdirAll(work, 0o750); err != nil {
		t.Fatal(err)
	}
	manager, err := NewWithConfig(filepath.Join(root, "shared"), Config{OwnerRoot: filepath.Join(root, "owners")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = manager.Close() })
	config := ClaudeConfig{NativeCommand: "/bin/true", BridgeCommand: "/bin/true", WorkDir: work}
	first, err := manager.PrepareClaude(t.Context(), "task", "node", 1, config)
	if err != nil {
		t.Fatal(err)
	}
	const duplicates = 12
	var wg sync.WaitGroup
	results := make(chan error, duplicates)
	for range duplicates {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, duplicateErr := manager.PrepareClaude(t.Context(), "task", "node", 1, config)
			results <- duplicateErr
		}()
	}
	wg.Wait()
	close(results)
	for duplicateErr := range results {
		if duplicateErr == nil {
			t.Fatal("duplicate Attempt was accepted")
		}
	}
	for _, socket := range []string{first.OwnerSocket, first.ProviderSocket} {
		connection, dialErr := net.Dial("unix", socket)
		if dialErr != nil {
			t.Fatalf("active socket %s was removed by duplicate: %v", socket, dialErr)
		}
		_ = connection.Close()
	}
}

func TestPrepareClaudeConcurrentFirstAttemptHasOneOwner(t *testing.T) {
	root := shortTempDir(t)
	work := filepath.Join(root, "work")
	if err := os.MkdirAll(work, 0o750); err != nil {
		t.Fatal(err)
	}
	manager, err := NewWithConfig(filepath.Join(root, "shared"), Config{OwnerRoot: filepath.Join(root, "owners")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = manager.Close() })
	config := ClaudeConfig{NativeCommand: "/bin/true", BridgeCommand: "/bin/true", WorkDir: work}
	start := make(chan struct{})
	results := make(chan struct {
		attach ClaudeAttach
		err    error
	}, 12)
	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			attach, prepareErr := manager.PrepareClaude(t.Context(), "task", "node", 1, config)
			results <- struct {
				attach ClaudeAttach
				err    error
			}{attach, prepareErr}
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	accepted := 0
	for result := range results {
		if result.err != nil {
			continue
		}
		accepted++
		for _, socket := range []string{result.attach.OwnerSocket, result.attach.ProviderSocket} {
			connection, dialErr := net.Dial("unix", socket)
			if dialErr != nil {
				t.Fatalf("winning endpoint socket unavailable: %v", dialErr)
			}
			_ = connection.Close()
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted %d concurrent owners, want one", accepted)
	}
}

type channelWriter struct{ lines chan<- string }

func (writer channelWriter) Write(payload []byte) (int, error) {
	writer.lines <- string(append([]byte(nil), payload...))
	return len(payload), nil
}

func assertClaudeLine(t *testing.T, lines <-chan string, fragment string) {
	t.Helper()
	select {
	case line := <-lines:
		if !strings.Contains(line, fragment) {
			t.Fatalf("Claude observer line = %q, want %q", line, fragment)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for Claude observer line containing %q", fragment)
	}
}

func TestClaudeNativeHelper(t *testing.T) {
	if os.Getenv("GO_WANT_CLAUDE_NATIVE_HELPER") != "1" {
		return
	}
	if !slices.Contains(os.Args, "--dangerously-skip-permissions") || slices.Contains(os.Args, "manual") || slices.Contains(os.Args, "--permission-mode") {
		_, _ = os.Stderr.WriteString("fake Claude did not receive the enforced full-access policy\n")
		os.Exit(4)
	}
	encoder := json.NewEncoder(os.Stdout)
	_ = encoder.Encode(map[string]any{"type": "system", "subtype": "init", "session_id": "session-claude"})
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		var request struct {
			Type      string `json:"type"`
			RequestID string `json:"request_id"`
			Request   struct {
				Subtype string `json:"subtype"`
			} `json:"request"`
		}
		if json.Unmarshal(scanner.Bytes(), &request) == nil && request.Type == "control_request" && request.Request.Subtype == "initialize" {
			_ = encoder.Encode(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": request.RequestID, "response": map[string]any{"commands": []any{}, "models": []map[string]string{{"value": "claude-test"}}}}})
			continue
		}
		_ = encoder.Encode(map[string]any{"type": "assistant", "echo": scanner.Text()})
	}
	os.Exit(0)
}
