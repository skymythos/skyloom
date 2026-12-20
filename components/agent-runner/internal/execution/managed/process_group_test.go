package managed

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
)

func TestDirectMCPShutdownStopsProxyChildren(t *testing.T) {
	root := t.TempDir()
	marker, pidFile := filepath.Join(root, "writes"), filepath.Join(root, "child.pid")
	t.Cleanup(func() {
		pid, _ := os.ReadFile(pidFile)
		if child, err := strconv.Atoi(strings.TrimSpace(string(pid))); err == nil && child > 0 {
			_ = syscall.Kill(child, syscall.SIGKILL)
		}
	})
	proxy := filepath.Join(root, "proxy")
	script := fmt.Sprintf("#!/bin/sh\nGO_PROCESS_GROUP_PROXY=1 exec %q -test.run=^TestManagedProxyCancellationHelper$\n", os.Args[0])
	if err := os.WriteFile(proxy, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	engine := NewSupervisorManagedEngine("owner", root, nil)
	setTestMCPProxyCommand(engine, proxy)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	request := managedrole.StartRequest{Capabilities: runnerv1.CapabilityLock{RemoteMCP: []runnerv1.RemoteMCPLock{{ID: "proxy"}}}, MCPSecrets: map[string]map[string]string{"proxy": {"GROUP_MARKER": marker, "GROUP_PID_FILE": pidFile}}}
	_, wait, err := engine.startMCPProxies(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	child, err := strconv.Atoi(strings.TrimSpace(string(pid)))
	if err != nil || child <= 0 {
		t.Fatalf("invalid child PID: %q", pid)
	}
	defer func() { _ = syscall.Kill(child, syscall.SIGKILL) }()
	shutdown := make(chan struct{})
	go func() { wait(); close(shutdown) }()
	engine.cancels["execution"] = cancel
	engine.shutdowns["execution"] = shutdown
	engine.Close()
	before, err := os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	after, err := os.ReadFile(marker)
	if err != nil || string(before) != string(after) {
		t.Fatalf("proxy child continued writing after engine shutdown: %v", err)
	}
}

func TestManagedProxyCancellationHelper(t *testing.T) {
	if os.Getenv("GO_PROCESS_GROUP_PROXY") != "1" {
		return
	}
	child := exec.Command("/bin/sh", "-c", `while :; do printf x >> "$1"; sleep 0.02; done`, "child", os.Getenv("GROUP_MARKER"))
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(os.Getenv("GROUP_PID_FILE"), []byte(strconv.Itoa(child.Process.Pid)), 0o600); err != nil {
		t.Fatal(err)
	}
	testManagedPollUntil(t, 5*time.Second, 10*time.Millisecond, func() bool {
		info, err := os.Stat(os.Getenv("GROUP_MARKER"))
		return err == nil && info.Size() > 0
	}, func() {
		t.Fatal("proxy child did not start writing")
	})
	listener, err := net.Listen("tcp", os.Getenv("FUSION_MCP_PROXY_LISTEN"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	for {
		connection, err := listener.Accept()
		if err != nil {
			return
		}
		_ = connection.Close()
	}
}
