package project

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// 普通启动不依赖 namespace；主动停止和启动中取消都必须回收父进程与同组子进程。
func TestCodeServerLauncherStopsDirectProcessGroup(t *testing.T) {
	for _, startup := range []bool{false, true} {
		t.Run(strconv.FormatBool(startup), func(t *testing.T) {
			root := projectIDETestDirectory(t)
			binary, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			script := filepath.Join(root, "code-server")
			if err = os.WriteFile(script, []byte("#!/bin/sh\nexec \"$FUSION_LIFECYCLE_BINARY\" -test.run=TestCodeServerLifecycleHelper\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			config := LaunchConfig{Root: root, SocketPath: filepath.Join(root, "server.sock"), Environment: []string{"FUSION_LIFECYCLE_BINARY=" + binary, "FUSION_LIFECYCLE_ROOT=" + root, "FUSION_LIFECYCLE_STARTUP=" + strconv.FormatBool(startup)}}
			finished := make(chan error, 1)
			launched := make(chan Process, 1)
			go func() {
				process, launchErr := (CodeServerLauncher{command: script}).Launch(ctx, config)
				if launchErr == nil {
					launched <- process
					return
				}
				finished <- launchErr
			}()
			parent := waitLifecyclePID(t, filepath.Join(root, "parent"))
			child := waitLifecyclePID(t, filepath.Join(root, "child"))
			t.Cleanup(func() { _ = syscall.Kill(parent, syscall.SIGKILL); _ = syscall.Kill(child, syscall.SIGKILL) })
			if startup {
				cancel()
			} else {
				select {
				case process := <-launched:
					go func() { finished <- process.Stop() }()
				case err = <-finished:
					t.Fatalf("launch failed: %v", err)
				case <-time.After(3 * time.Second):
					t.Fatal("launcher did not become ready")
				}
			}
			select {
			case err = <-finished:
				if startup && err == nil {
					t.Fatal("canceled startup succeeded")
				}
				if !startup && err != nil {
					t.Fatal(err)
				}
			case <-time.After(4 * time.Second):
				t.Fatal("launcher did not stop")
			}
			assertLifecycleProcessStopped(t, parent)
			assertLifecycleProcessStopped(t, child)
		})
	}
}

func TestCodeServerLifecycleHelper(t *testing.T) {
	root := os.Getenv("FUSION_LIFECYCLE_ROOT")
	if root == "" {
		return
	}
	if os.Getenv("FUSION_LIFECYCLE_CHILD") == "1" {
		_ = os.WriteFile(filepath.Join(root, "child"), []byte(strconv.Itoa(os.Getpid())), 0o600)
		select {}
	}
	_ = os.WriteFile(filepath.Join(root, "parent"), []byte(strconv.Itoa(os.Getpid())), 0o600)
	child := exec.Command(os.Args[0], "-test.run=TestCodeServerLifecycleHelper")
	child.Env = append(os.Environ(), "FUSION_LIFECYCLE_CHILD=1")
	child.Stdout, child.Stderr = os.Stdout, os.Stderr
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("FUSION_LIFECYCLE_STARTUP") == "true" {
		select {}
	}
	listener, err := net.Listen("unix", filepath.Join(root, "server.sock"))
	if err != nil {
		t.Fatal(err)
	}
	_ = http.Serve(listener, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = fmt.Fprint(w, "ready") }))
}

func waitLifecyclePID(t *testing.T, name string) int {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		if raw, err := os.ReadFile(name); err == nil {
			if pid, err := strconv.Atoi(string(raw)); err == nil {
				return pid
			}
		}
		select {
		case <-deadline.C:
			t.Fatalf("process did not start: %s", name)
			return 0
		case <-ticker.C:
		}
	}
}

func assertLifecycleProcessStopped(t *testing.T, pid int) {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(time.Second)
	defer deadline.Stop()
	for {
		status, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
		if err != nil || strings.HasPrefix(strings.TrimSpace(string(status)), "Z") {
			return
		}
		select {
		case <-deadline.C:
			t.Fatalf("process %d survived launcher shutdown", pid)
		case <-ticker.C:
		}
	}
}
