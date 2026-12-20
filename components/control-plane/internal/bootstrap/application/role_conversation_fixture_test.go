package application

import (
	"bufio"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 父测试拥有 SQLite 与二进制目录；即使强制结束子进程，t.TempDir 仍会清理它们。
func startConversationRunner(t *testing.T, name, enabled, owner, prefix string) string {
	t.Helper()
	runnerDir := filepath.Join(repoRootFromWD(t), "components", "agent-runner")
	dir := t.TempDir()
	// macOS 的 /var 是符号链接；Runner 要求规范化后的物理路径。
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(dir, "data")
	if err = os.Mkdir(data, 0700); err != nil {
		t.Fatal(err)
	}
	binary := cachedGoBinary(t, runnerDir, "test", "-c", "./internal/agentconversation/")
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	cmd := exec.Command(binary, "-test.run", "^"+name+"$", "-test.timeout", "180s")
	cmd.Env = append(os.Environ(), enabled+"=1", "FUSION_DUAL_END_OWNER="+owner, "FUSION_CONVERSATION_FIXTURE_DIR="+data)
	reader, writer := io.Pipe()
	cmd.Stdout, cmd.Stderr = writer, writer
	if err := cmd.Start(); err != nil {
		_ = reader.Close()
		_ = writer.Close()
		t.Fatal(err)
	}
	done := make(chan struct{})
	ready := make(chan string, 1)
	go func() {
		defer close(done)
		scanner := bufio.NewScanner(reader)
		for scanner.Scan() {
			if address, ok := strings.CutPrefix(scanner.Text(), prefix); ok {
				select {
				case ready <- strings.TrimSpace(address):
				default:
				}
			}
		}
		close(ready)
	}()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		_ = writer.Close()
		_ = reader.Close()
		<-done
	})
	select {
	case address := <-ready:
		if address == "" {
			t.Fatal("fixture exited before readiness")
		}
		return address
	case <-ctx.Done():
		t.Fatal("fixture readiness timed out")
	}
	return ""
}
