package codemode

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestCollectProcessWaitsForQueryEOFBeforeClosing(t *testing.T) {
	testRunner(t)
	pipes, err := openPipes()
	if err != nil {
		t.Fatal(err)
	}
	defer pipes.close()
	// 延迟查询 EOF，确定性地覆盖子进程退出后读取器尚未完成的窗口。
	fd, err := unix.FcntlInt(pipes.childRequests.Fd(), unix.F_DUPFD_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	held := os.NewFile(uintptr(fd), "held-query-writer")
	defer func() { _ = held.Close() }()
	runCtx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	command := exec.CommandContext(runCtx, "node", "-e", `require('node:fs').writeSync(5, '{"status":"completed","result":{"ok":true}}')`)
	command.ExtraFiles = []*os.File{pipes.childRequests, pipes.childResponses, pipes.childTerminal}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	finished := make(chan Result, 1)
	go func() {
		finished <- collectProcess(t.Context(), runCtx, cancel, command, pipes, Result{Status: "failed"}, nil, DefaultBudget())
	}()
	<-runCtx.Done()
	select {
	case result := <-finished:
		t.Fatalf("collected before query EOF: %+v", result)
	case <-time.After(100 * time.Millisecond):
	}
	if err := held.Close(); err != nil {
		t.Fatal(err)
	}
	result := <-finished
	if result.Status != "completed" || result.ErrorCode != "" || string(result.Value) != `{"ok":true}` {
		t.Fatalf("lost completed terminal during cleanup: %+v", result)
	}
}
