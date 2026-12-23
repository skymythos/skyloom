package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentbridge"
)

func TestClaudeArgumentsAndExitCodePassThrough(t *testing.T) {
	root, err := os.MkdirTemp("/tmp", "fusion-bridge-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	path := filepath.Join(root, "owner.sock")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	arguments := []string{"--help", "--version", "--model", "fixture", "--", "prompt value"}
	handshake := make(chan agentbridge.StreamHandshake, 1)
	serverError := make(chan error, 1)
	go func() {
		connection, err := listener.Accept()
		if err != nil {
			serverError <- err
			return
		}
		defer connection.Close()
		var received agentbridge.StreamHandshake
		if err := json.NewDecoder(connection).Decode(&received); err != nil {
			serverError <- err
			return
		}
		handshake <- received
		code := 23
		serverError <- json.NewEncoder(connection).Encode(agentbridge.StreamFrame{Stream: "exit", ExitCode: &code})
	}()
	t.Setenv("FUSION_CLAUDE_OWNER_SOCKET", path)
	var output, errorOutput bytes.Buffer
	code := Execute(t.Context(), arguments, bytes.NewReader(nil), &output, &errorOutput)
	if code != 23 {
		t.Fatalf("exit code=%d stderr=%q", code, errorOutput.String())
	}
	if output.Len() != 0 || errorOutput.Len() != 0 {
		t.Fatalf("unexpected CLI output: stdout=%q stderr=%q", output.String(), errorOutput.String())
	}
	if err := <-serverError; err != nil {
		t.Fatal(err)
	}
	received := <-handshake
	if received.Role != "owner" || !reflect.DeepEqual(received.Arguments, arguments) {
		t.Fatalf("handshake=%+v", received)
	}
}

func TestBridgeErrorDoesNotEchoUpstreamArguments(t *testing.T) {
	t.Setenv("FUSION_CLAUDE_OWNER_SOCKET", "")
	t.Setenv("FUSION_CODEX_SOCKET", "")
	t.Setenv("FUSION_SESSION_BINDING", "")
	secret := "--token=never-print-this"
	var output, errorOutput bytes.Buffer
	code := Execute(context.Background(), []string{"--help", secret}, bytes.NewReader(nil), &output, &errorOutput)
	if code != 1 || !strings.Contains(errorOutput.String(), "fusion-agent-bridge: unsupported Agent executable contract") {
		t.Fatalf("code=%d stderr=%q", code, errorOutput.String())
	}
	if output.Len() != 0 || strings.Contains(errorOutput.String(), secret) || strings.Contains(errorOutput.String(), "Usage:") {
		t.Fatalf("upstream arguments leaked or Cobra help intercepted: stdout=%q stderr=%q", output.String(), errorOutput.String())
	}
}

func TestCodexBindingFailureKeepsOriginalError(t *testing.T) {
	t.Setenv("FUSION_CLAUDE_OWNER_SOCKET", "")
	t.Setenv("FUSION_CODEX_SOCKET", "")
	t.Setenv("FUSION_SESSION_BINDING", filepath.Join(t.TempDir(), "missing.json"))
	var output, errorOutput bytes.Buffer
	code := Execute(t.Context(), []string{"app-server", "--token=never-print-this"}, bytes.NewReader(nil), &output, &errorOutput)
	if code != 1 || !strings.Contains(errorOutput.String(), "fusion-agent-bridge: read session binding:") {
		t.Fatalf("code=%d stderr=%q", code, errorOutput.String())
	}
	if strings.Contains(errorOutput.String(), "never-print-this") {
		t.Fatal("upstream argument leaked")
	}
}
