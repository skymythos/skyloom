package acpdriver

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	dagrun "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/model"
)

func TestDirectACPCancellationStopsAdapterChildren(t *testing.T) {
	root := t.TempDir()
	marker, pidFile := filepath.Join(root, "writes"), filepath.Join(root, "child.pid")
	t.Cleanup(func() {
		pid, _ := os.ReadFile(pidFile)
		if child, err := strconv.Atoi(strings.TrimSpace(string(pid))); err == nil && child > 0 {
			_ = syscall.Kill(child, syscall.SIGKILL)
		}
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	resolved := model.Resolved{GatewayID: "gw", ProviderID: "openai", ModelID: "gpt-test", Model: "gpt-test", Protocol: "openai-responses", BaseURL: "https://gateway.example/v1", Secret: "secret"}
	driver, err := New(Config{Model: resolved, Adapters: map[string]Adapter{"codex": {
		RuntimeID: "codex", Version: "test", Command: []string{"/bin/sh", "-c", `sh -c 'while :; do printf x >> "$1"; sleep 0.02; done' child "$1" & echo $! > "$2"; wait`, "adapter", marker, pidFile},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	request := dagrun.StageRequest{TaskID: "task", Attempt: 1, Stage: dagrun.Stage{ID: "node", AgentRuntime: dagrun.AgentRuntimeSelection{RuntimeID: "codex", AdapterVersion: "test", ProtocolVersion: 1}}, Model: dagrun.ModelSelection{GatewayID: resolved.GatewayID, Profile: resolved.Model, ProviderID: resolved.ProviderID, ModelID: resolved.ModelID, Protocol: resolved.Protocol}, WorkDir: root, RuntimeDir: root, AttemptDir: root, OutputDir: root}
	done := make(chan error, 1)
	go func() { done <- driver.Execute(ctx, request) }()
	child := waitACPChild(t, marker, pidFile, done)
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("canceled ACP execution succeeded")
		}
	case <-time.After(3 * time.Second):
		_ = syscall.Kill(child, syscall.SIGKILL)
		<-done
		t.Fatal("adapter child retained ACP pipes after cancellation")
	}
	before, err := os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	after, err := os.ReadFile(marker)
	if err != nil || string(before) != string(after) {
		t.Fatalf("adapter child continued writing after Execute returned: %v", err)
	}
}

func waitACPChild(t *testing.T, marker, pidFile string, done <-chan error) int {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		pid, err := os.ReadFile(pidFile)
		content, contentErr := os.ReadFile(marker)
		if err == nil && contentErr == nil && len(content) > 0 {
			child, parseErr := strconv.Atoi(strings.TrimSpace(string(pid)))
			if parseErr != nil || child <= 0 {
				t.Fatalf("invalid child PID: %q", pid)
			}
			return child
		}
		select {
		case err := <-done:
			t.Fatalf("ACP exited before child started: %v", err)
		case <-deadline:
			t.Fatal("adapter child did not start")
		case <-time.After(10 * time.Millisecond):
		}
	}
}
