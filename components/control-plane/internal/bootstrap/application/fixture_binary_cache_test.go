package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

type cachedBinaryEntry struct {
	once   sync.Once
	binary string
	err    error
}

var fixtureBinaryCache = struct {
	mu       sync.Mutex
	dir      string
	ownedDir string
	entries  map[string]*cachedBinaryEntry
}{
	entries: map[string]*cachedBinaryEntry{},
}

func TestMain(m *testing.M) {
	code := m.Run()
	cleanupFixtureBinaryCache()
	os.Exit(code)
}

func cleanupFixtureBinaryCache() {
	fixtureBinaryCache.mu.Lock()
	owned := fixtureBinaryCache.ownedDir
	fixtureBinaryCache.dir = ""
	fixtureBinaryCache.ownedDir = ""
	fixtureBinaryCache.entries = map[string]*cachedBinaryEntry{}
	fixtureBinaryCache.mu.Unlock()
	if owned != "" {
		_ = os.RemoveAll(owned)
	}
}

// repoRootFromWD 通过当前工作目录向上定位包含 go.work 的仓库根目录，兼容 -trimpath 构建。
func repoRootFromWD(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("get working directory: %v", err)
	}
	dir, err := filepath.EvalSymlinks(wd)
	if err != nil {
		dir = wd
	}
	for {
		if _, statErr := os.Stat(filepath.Join(dir, "go.work")); statErr == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("locate repository root containing go.work from %s", wd)
		}
		dir = parent
	}
}

func ensureFixtureCacheDir() (string, error) {
	if fixtureBinaryCache.dir != "" {
		return fixtureBinaryCache.dir, nil
	}
	shared := strings.TrimSpace(os.Getenv("FUSION_FIXTURE_BIN_DIR"))
	if shared != "" {
		if err := os.MkdirAll(shared, 0o700); err != nil {
			return "", err
		}
		resolved, err := filepath.EvalSymlinks(shared)
		if err != nil {
			return "", err
		}
		fixtureBinaryCache.dir = resolved
		return resolved, nil
	}
	dir, err := os.MkdirTemp("", "fusion-fixture-bin-*")
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	fixtureBinaryCache.dir = resolved
	fixtureBinaryCache.ownedDir = resolved
	return resolved, nil
}

func fixtureBinaryReady(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Size() > 0
}

func buildFixtureBinary(workDir, binary string, buildArgs []string) error {
	if fixtureBinaryReady(binary) {
		return nil
	}
	lockFile, err := os.OpenFile(binary+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("open fixture lock %s: %w", binary, err)
	}
	defer func() { _ = lockFile.Close() }()
	if err := syscall.Flock(int(lockFile.Fd()), syscall.LOCK_EX); err != nil {
		return fmt.Errorf("lock fixture build %s: %w", binary, err)
	}
	defer func() { _ = syscall.Flock(int(lockFile.Fd()), syscall.LOCK_UN) }()
	if fixtureBinaryReady(binary) {
		return nil
	}

	tmpPath := fmt.Sprintf("%s.tmp.%d", binary, os.Getpid())
	args := make([]string, 0, len(buildArgs)+3)
	args = append(args, buildArgs[0])
	if !slices.Contains(buildArgs, "-trimpath") {
		args = append(args, "-trimpath")
	}
	args = append(args, buildArgs[1:len(buildArgs)-1]...)
	args = append(args, "-o", tmpPath, buildArgs[len(buildArgs)-1])

	// 使用独立超时上下文，避免首个调用方结束时取消正在等待编译的并发测试。
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = workDir
	if output, err := cmd.CombinedOutput(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("build fixture (%s %v): %w\n%s", workDir, args, err, output)
	}
	if err := os.Rename(tmpPath, binary); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("publish fixture binary %s: %w", binary, err)
	}
	return nil
}

// cachedGoBinary 在单次测试进程及共享 FUSION_FIXTURE_BIN_DIR 的分片进程间复用编译产物。
func cachedGoBinary(t *testing.T, workDir string, buildArgs ...string) string {
	t.Helper()
	if len(buildArgs) < 2 {
		t.Fatalf("invalid build args: %v", buildArgs)
	}
	key := workDir + "\x00" + strings.Join(buildArgs, "\x00")
	fixtureBinaryCache.mu.Lock()
	dir, err := ensureFixtureCacheDir()
	if err != nil {
		fixtureBinaryCache.mu.Unlock()
		t.Fatalf("create fixture binary cache dir: %v", err)
	}
	entry, ok := fixtureBinaryCache.entries[key]
	if !ok {
		sum := sha256.Sum256([]byte(key))
		entry = &cachedBinaryEntry{
			binary: filepath.Join(dir, "bin-"+hex.EncodeToString(sum[:8])),
		}
		fixtureBinaryCache.entries[key] = entry
	}
	fixtureBinaryCache.mu.Unlock()

	entry.once.Do(func() {
		entry.err = buildFixtureBinary(workDir, entry.binary, buildArgs)
	})
	if entry.err != nil {
		t.Fatal(entry.err)
	}
	return entry.binary
}
