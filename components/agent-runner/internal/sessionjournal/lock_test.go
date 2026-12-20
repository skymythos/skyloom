package sessionjournal

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestLockConflict(t *testing.T) {
	path := testPath(t)
	first := openTest(t, path, Options{})
	if _, err := Open(path, Options{}); !errors.Is(err, ErrLocked) {
		t.Fatalf("second Open error = %v, want ErrLocked", err)
	}
	closeJournal(t, first)
	reopened, err := Open(path, Options{})
	if err != nil {
		t.Fatalf("Open after Close: %v", err)
	}
	if err := reopened.Close(); err != nil {
		t.Fatalf("Close reopened: %v", err)
	}
}

func TestSymlinkAliasUsesSameLock(t *testing.T) {
	dir := t.TempDir()
	realPath := filepath.Join(dir, "real.log")
	aliasPath := filepath.Join(dir, "alias.log")
	j := openTest(t, realPath, Options{})
	if err := os.Symlink(realPath, aliasPath); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if _, err := Open(aliasPath, Options{}); !errors.Is(err, ErrLocked) {
		t.Fatalf("Open through symlink = %v, want ErrLocked", err)
	}
	closeJournal(t, j)
	reopened, err := Open(aliasPath, Options{})
	if err != nil {
		t.Fatalf("Open symlink after Close: %v", err)
	}
	if err := reopened.Close(); err != nil {
		t.Fatalf("Close reopened: %v", err)
	}
}

func TestUnrelatedJournalsAreIndependent(t *testing.T) {
	dir := t.TempDir()
	pathA := dir + "/a.log"
	pathB := dir + "/b.log"
	a := openTest(t, pathA, Options{})
	b := openTest(t, pathB, Options{})

	if _, err := b.Append([]byte(`{"journal":"b"}`)); err != nil {
		t.Fatalf("append b: %v", err)
	}
	if _, err := a.Append([]byte(`{"journal":"a"}`)); err != nil {
		t.Fatalf("append a: %v", err)
	}
	if records := mustReadAll(t, b); len(records) != 1 || string(records[0].Payload) != `{"journal":"b"}` {
		t.Fatalf("b records = %+v", records)
	}
	if records := mustReadAll(t, a); len(records) != 1 || string(records[0].Payload) != `{"journal":"a"}` {
		t.Fatalf("a records = %+v", records)
	}
}

func TestLockHelperProcess(t *testing.T) {
	path := os.Getenv("SESSIONJOURNAL_LOCK_HELPER_PATH")
	if path == "" {
		t.Skip("helper process only")
	}
	j, err := Open(path, Options{})
	if err != nil {
		t.Fatalf("helper Open: %v", err)
	}
	defer func() { _ = j.Close() }()
	fmt.Println("READY")
	_, _ = io.Copy(io.Discard, os.Stdin)
}

func TestCrossProcessLock(t *testing.T) {
	path := testPath(t)
	cmd, stdin, stderr := startLockHelper(t, path)
	if _, err := Open(path, Options{}); !errors.Is(err, ErrLocked) {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		t.Fatalf("cross-process Open error = %v, want ErrLocked", err)
	}
	if err := stdin.Close(); err != nil {
		t.Fatalf("close helper stdin: %v", err)
	}
	if err := waitCommand(cmd, 10*time.Second); err != nil {
		t.Fatalf("helper failed: %v\nstderr: %s", err, stderr.String())
	}
}

func startLockHelper(t *testing.T, path string) (*exec.Cmd, io.WriteCloser, *bytes.Buffer) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestLockHelperProcess$", "-test.count=1")
	cmd.Env = append(os.Environ(), "SESSIONJOURNAL_LOCK_HELPER_PATH="+path)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("helper stdin: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("helper stdout: %v", err)
	}
	stderr := &bytes.Buffer{}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start helper: %v", err)
	}
	t.Cleanup(func() {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
	})
	ready := make(chan bool, 1)
	go scanForReady(stdout, ready)
	select {
	case ok := <-ready:
		if !ok {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			t.Fatalf("helper exited before READY: %s", stderr.String())
		}
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatalf("helper did not become ready: %s", stderr.String())
	}
	return cmd, stdin, stderr
}

func scanForReady(r io.Reader, ready chan<- bool) {
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		if scanner.Text() == "READY" {
			ready <- true
			return
		}
	}
	ready <- false
}

func waitCommand(cmd *exec.Cmd, timeout time.Duration) error {
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return err
	case <-time.After(timeout):
		_ = cmd.Process.Kill()
		<-done
		return errors.New("helper timeout")
	}
}
