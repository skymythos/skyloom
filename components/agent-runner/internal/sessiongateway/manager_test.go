package sessiongateway

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestManagerPublishesAttemptScopedBindingAndObserverEvents(t *testing.T) {
	root := shortTempDir(t)
	manager, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = manager.Close() })
	binding, err := manager.Open(Binding{TaskID: "task-1", WorkNodeID: "build", Attempt: 2, RuntimeGeneration: 3, WorkDir: filepath.Join(root, "worktree"), AgentRuntime: "codex@1.2.0", ACPSessionID: "thread-1", NativeSessionID: "thread-1"})
	if err != nil {
		t.Fatal(err)
	}
	if binding.BindingRevision != 1 || binding.ObserverSocket == "" {
		t.Fatalf("binding = %#v", binding)
	}
	if _, err := os.Stat(filepath.Join(root, "bindings", keyDigest(Key("task-1", "build", 2))+".json")); err != nil {
		t.Fatal(err)
	}
	connection, err := net.Dial("unix", binding.ObserverSocket)
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	if _, err := connection.Write([]byte(`{"version":1,"taskId":"task-1","workNodeId":"build","attempt":2,"observer":"test"}` + "\n")); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(connection)
	readJSONLine(t, reader, "binding")
	if err := manager.UpdateStatus("task-1", "build", 2, "running"); err != nil {
		t.Fatal(err)
	}
	readJSONLine(t, reader, "binding")
	if err := manager.Publish("task-1", "build", 2, "session.update", map[string]string{"message": "working"}); err != nil {
		t.Fatal(err)
	}
	readJSONLine(t, reader, "session.update")
	if err := manager.CloseBinding("task-1", "build", 2, "completed"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	terminal, err := WaitForBinding(ctx, root, "task-1", "build", 2)
	if err != nil || terminal.TurnStatus != "completed" || terminal.BindingRevision != 3 {
		t.Fatalf("terminal = %#v, err = %v", terminal, err)
	}
}

func TestManagerRejectsCrossAttemptObserverHandshake(t *testing.T) {
	root := shortTempDir(t)
	manager, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = manager.Close() })
	binding, err := manager.Open(Binding{TaskID: "task-1", WorkNodeID: "build", Attempt: 1, RuntimeGeneration: 1, WorkDir: filepath.Join(root, "worktree"), AgentRuntime: "claude@0.84.0", ACPSessionID: "session-1", NativeSessionID: "session-1"})
	if err != nil {
		t.Fatal(err)
	}
	connection, err := net.Dial("unix", binding.ObserverSocket)
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	_, _ = connection.Write([]byte(`{"version":1,"taskId":"task-1","workNodeId":"build","attempt":2}` + "\n"))
	_ = connection.SetReadDeadline(time.Now().Add(time.Second))
	if line, _ := bufio.NewReader(connection).ReadBytes('\n'); len(line) != 0 {
		t.Fatalf("cross-attempt observer received %q", line)
	}
}

func shortTempDir(t *testing.T) string {
	t.Helper()
	root, err := os.MkdirTemp("/tmp", "fusion-sg-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	return root
}

func readJSONLine(t *testing.T, reader *bufio.Reader, wantType string) {
	t.Helper()
	line, err := reader.ReadBytes('\n')
	if err != nil {
		t.Fatal(err)
	}
	var envelope struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(line, &envelope); err != nil || envelope.Type != wantType {
		t.Fatalf("event = %s, err = %v", line, err)
	}
}
