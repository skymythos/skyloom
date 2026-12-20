package development

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func developmentToolsTestHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	for _, name := range []string{"PYTHONUSERBASE", "PNPM_HOME", "CARGO_HOME", "GOPATH", "GOBIN", "GRADLE_USER_HOME", "XDG_CACHE_HOME", "PIP_CACHE_DIR", "NPM_CONFIG_CACHE", "NPM_CONFIG_USERCONFIG", "NPM_CONFIG_GLOBALCONFIG", "NPM_CONFIG_PREFIX"} {
		t.Setenv(name, "")
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "npm"), []byte("#!/bin/sh\nprintf '%s\\n' \"$FUSION_TEST_NPM_PREFIX\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+"/usr/bin:/bin")
	t.Setenv("FUSION_TEST_NPM_PREFIX", filepath.Join(home, ".local"))
	return home
}

func TestDevelopmentToolsInstallsSharedEnvironmentIdempotently(t *testing.T) {
	home := developmentToolsTestHome(t)
	originalPath := os.Getenv("PATH")
	if err := prepareDevelopmentTools(context.Background(), home); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"PYTHONUSERBASE": filepath.Join(home, ".local"), "PNPM_HOME": filepath.Join(home, ".local", "share", "pnpm"),
		"CARGO_HOME": filepath.Join(home, ".cargo"), "GOPATH": filepath.Join(home, "go"),
		"NPM_CONFIG_USERCONFIG": filepath.Join(home, ".npmrc"), "GRADLE_USER_HOME": filepath.Join(home, ".gradle"),
	} {
		if got := os.Getenv(name); got != want {
			t.Fatalf("%s = %q, want %q", name, got, want)
		}
	}
	path := os.Getenv("PATH")
	if !strings.HasPrefix(path, originalPath+string(os.PathListSeparator)) {
		t.Fatalf("changed existing command priority: %s", path)
	}
	for _, bin := range []string{filepath.Join(home, ".local", "bin"), filepath.Join(home, ".local", "share", "pnpm"), filepath.Join(home, "go", "bin"), filepath.Join(home, ".cargo", "bin")} {
		if !strings.Contains(path, bin) {
			t.Fatalf("missing executable path %s", bin)
		}
		if _, err := os.Stat(bin); err != nil {
			t.Fatal(err)
		}
	}
	if err := prepareDevelopmentTools(context.Background(), home); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("PATH"); got != path {
		t.Fatalf("restart duplicated PATH: %s", got)
	}
	config, err := os.ReadFile(os.Getenv("NPM_CONFIG_GLOBALCONFIG"))
	if err != nil || string(config) != "prefix="+filepath.Join(home, ".local")+"\n" {
		t.Fatalf("default npm prefix: %q, %v", config, err)
	}
	if os.Getenv("NPM_CONFIG_PREFIX") != "" {
		t.Fatal("default prefix must not override user npmrc")
	}
}

func TestDevelopmentToolsPreservesCustomDirectoriesAndNPMConfiguration(t *testing.T) {
	home := developmentToolsTestHome(t)
	custom := t.TempDir()
	for name, value := range map[string]string{
		"PYTHONUSERBASE": custom + "/python", "PNPM_HOME": custom + "/pnpm", "CARGO_HOME": custom + "/cargo",
		"GOPATH": custom + "/go", "GOBIN": custom + "/gobin", "NPM_CONFIG_GLOBALCONFIG": custom + "/npmrc",
		"NPM_CONFIG_USERCONFIG": custom + "/user-npmrc", "NPM_CONFIG_CACHE": custom + "/cache",
	} {
		t.Setenv(name, value)
	}
	t.Setenv("FUSION_TEST_NPM_PREFIX", custom+"/npm")
	if err := os.WriteFile(custom+"/user-npmrc", []byte("prefix="+custom+"/npm\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := prepareDevelopmentTools(context.Background(), home); err != nil {
		t.Fatal(err)
	}
	for _, bin := range []string{custom + "/python/bin", custom + "/pnpm", custom + "/cargo/bin", custom + "/gobin", custom + "/npm/bin"} {
		if !strings.Contains(os.Getenv("PATH"), bin) {
			t.Fatalf("custom path missing: %s", bin)
		}
	}
	if os.Getenv("NPM_CONFIG_GLOBALCONFIG") != custom+"/npmrc" || os.Getenv("NPM_CONFIG_CACHE") != custom+"/cache" {
		t.Fatal("custom npm environment changed")
	}
	data, err := os.ReadFile(custom + "/user-npmrc")
	if err != nil || string(data) != "prefix="+custom+"/npm\n" {
		t.Fatalf("user npmrc overwritten: %q, %v", data, err)
	}
}

func TestDevelopmentToolsRejectsBrokenNPMProbe(t *testing.T) {
	home := developmentToolsTestHome(t)
	t.Setenv("FUSION_TEST_NPM_PREFIX", "relative-or-invalid\nextra-line")
	if err := prepareDevelopmentTools(context.Background(), home); err == nil {
		t.Fatal("invalid prefix was accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := prepareDevelopmentTools(ctx, home); err == nil {
		t.Fatal("cancelled initialization succeeded")
	}
}

func TestDevelopmentNPMDefaultsPreservesExistingConfiguration(t *testing.T) {
	t.Parallel()
	config := filepath.Join(t.TempDir(), "npmrc")
	if err := os.WriteFile(config, []byte("prefix=/custom\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeDevelopmentNPMDefaults(config, "/default"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(config)
	if err != nil || string(data) != "prefix=/custom\n" {
		t.Fatalf("existing config changed: %q, %v", data, err)
	}
}

func TestPreferDevelopmentGoToolchain(t *testing.T) {
	t.Parallel()
	for configured, want := range map[string]string{"": "auto", "local": "auto", "go1.25.0": "go1.25.0"} {
		environment := map[string]string{"GOTOOLCHAIN": configured}
		lookup := func(name string) (string, bool) { value, ok := environment[name]; return value, ok }
		setenv := func(name, value string) error { environment[name] = value; return nil }
		if err := preferDevelopmentGoToolchain(lookup, setenv); err != nil {
			t.Fatal(err)
		}
		if environment["GOTOOLCHAIN"] != want {
			t.Fatalf("GOTOOLCHAIN %q -> %q, want %q", configured, environment["GOTOOLCHAIN"], want)
		}
	}
}

// npm 子进程持有输出管道时，取消初始化仍须回收同组进程并有界完成。
func TestDevelopmentNPMPrefixCancellationStopsChild(t *testing.T) {
	home := developmentToolsTestHome(t)
	bin, _, _ := strings.Cut(os.Getenv("PATH"), string(os.PathListSeparator))
	marker := filepath.Join(home, "npm-child")
	t.Setenv("FUSION_TEST_NPM_CHILD", marker)
	script := "#!/bin/sh\nsleep 300 & echo $! > \"$FUSION_TEST_NPM_CHILD\"\nwait\n"
	if err := os.WriteFile(filepath.Join(bin, "npm"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	finished := make(chan error, 1)
	go func() { _, err := developmentNPMPrefix(ctx, home); finished <- err }()
	child := waitDevelopmentNPMChild(t, marker)
	t.Cleanup(func() { _ = syscall.Kill(child, syscall.SIGKILL) })
	cancel()
	select {
	case err := <-finished:
		if err == nil {
			t.Fatal("canceled npm probe succeeded")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("npm cancellation did not finish")
	}
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(time.Second)
	defer deadline.Stop()
	for {
		status, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(child)).Output()
		if err != nil || strings.HasPrefix(strings.TrimSpace(string(status)), "Z") {
			return
		}
		select {
		case <-deadline.C:
			t.Fatal("npm child survived cancellation")
		case <-ticker.C:
		}
	}
}

func waitDevelopmentNPMChild(t *testing.T, marker string) int {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	for {
		if raw, err := os.ReadFile(marker); err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil {
				return pid
			}
		}
		select {
		case <-deadline.C:
			t.Fatal("npm child did not start")
			return 0
		case <-ticker.C:
		}
	}
}

func TestDevelopmentToolsCacheHitSkipsNPMSubprocess(t *testing.T) {
	home := developmentToolsTestHome(t)
	bin, _, _ := strings.Cut(os.Getenv("PATH"), string(os.PathListSeparator))
	counterFile := filepath.Join(home, "npm-calls")
	t.Setenv("FUSION_TEST_NPM_CALLS", counterFile)
	script := "#!/bin/sh\nprintf 'x' >> \"$FUSION_TEST_NPM_CALLS\"\nprintf '%s\\n' \"$FUSION_TEST_NPM_PREFIX\"\n"
	if err := os.WriteFile(filepath.Join(bin, "npm"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := prepareDevelopmentTools(context.Background(), home); err != nil {
		t.Fatal(err)
	}
	if err := prepareDevelopmentTools(context.Background(), home); err != nil {
		t.Fatal(err)
	}
	calls, err := os.ReadFile(counterFile)
	if err != nil || string(calls) != "x" {
		t.Fatalf("expected exactly 1 npm subprocess call (cache hit on 2nd), got %q, %v", string(calls), err)
	}
}

func TestDevelopmentToolsCacheInvalidationAndCorruptionFallback(t *testing.T) {
	home := developmentToolsTestHome(t)
	bin, _, _ := strings.Cut(os.Getenv("PATH"), string(os.PathListSeparator))
	counterFile := filepath.Join(home, "npm-calls")
	t.Setenv("FUSION_TEST_NPM_CALLS", counterFile)
	script := "#!/bin/sh\nprintf 'x' >> \"$FUSION_TEST_NPM_CALLS\"\nprintf '%s\\n' \"$FUSION_TEST_NPM_PREFIX\"\n"
	npmBin := filepath.Join(bin, "npm")
	if err := os.WriteFile(npmBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. Initial run populates cache (call 1).
	if err := prepareDevelopmentTools(context.Background(), home); err != nil {
		t.Fatal(err)
	}

	// 2. Corrupt cache -> falls back to npm (call 2) and repairs cache.
	cachePath := filepath.Join(home, toolEnvCacheRelPath)
	if err := os.WriteFile(cachePath, []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := prepareDevelopmentTools(context.Background(), home); err != nil {
		t.Fatal(err)
	}

	// 3. Invalid cached path -> falls back to npm (call 3).
	if err := os.WriteFile(cachePath, []byte(`{"fingerprint":{},"npmPrefix":"relative/path"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := prepareDevelopmentTools(context.Background(), home); err != nil {
		t.Fatal(err)
	}

	// 4. Modify ~/.npmrc -> invalidates cache (call 4).
	if err := os.WriteFile(filepath.Join(home, ".npmrc"), []byte("prefix="+filepath.Join(home, ".local")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := prepareDevelopmentTools(context.Background(), home); err != nil {
		t.Fatal(err)
	}

	// 5. Modify ~/.config/fusion/npmrc -> invalidates cache (call 5).
	globalNPMRC := filepath.Join(home, ".config", "fusion", "npmrc")
	if err := os.WriteFile(globalNPMRC, []byte("prefix="+filepath.Join(home, ".local")+"\n# edited\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := prepareDevelopmentTools(context.Background(), home); err != nil {
		t.Fatal(err)
	}

	// 6. Change NPM_CONFIG_PREFIX -> invalidates cache (call 6).
	t.Setenv("NPM_CONFIG_PREFIX", filepath.Join(home, "custom-npm"))
	t.Setenv("FUSION_TEST_NPM_PREFIX", filepath.Join(home, "custom-npm"))
	if err := prepareDevelopmentTools(context.Background(), home); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(os.Getenv("PATH"), filepath.Join(home, "custom-npm", "bin")) {
		t.Fatalf("PATH missing updated npm prefix: %s", os.Getenv("PATH"))
	}

	// 7. Touch npm binary -> invalidates cache (call 7).
	future := time.Now().Add(time.Minute)
	if err := os.Chtimes(npmBin, future, future); err != nil {
		t.Fatal(err)
	}
	if err := prepareDevelopmentTools(context.Background(), home); err != nil {
		t.Fatal(err)
	}

	// 8. Repeat without changes -> cache hit (still 7 calls).
	if err := prepareDevelopmentTools(context.Background(), home); err != nil {
		t.Fatal(err)
	}
	calls, err := os.ReadFile(counterFile)
	if err != nil || len(calls) != 7 {
		t.Fatalf("expected 7 npm subprocess calls, got %d (%q), err=%v", len(calls), string(calls), err)
	}

	// 9. Symlinked npm binary in PATH still caches and hits cleanly.
	symBin := t.TempDir()
	if err := os.Symlink(npmBin, filepath.Join(symBin, "npm")); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	t.Setenv("PATH", symBin+string(os.PathListSeparator)+"/usr/bin:/bin")
	if err := prepareDevelopmentTools(context.Background(), home); err != nil {
		t.Fatal(err)
	}
	if err := prepareDevelopmentTools(context.Background(), home); err != nil {
		t.Fatal(err)
	}
	calls, err = os.ReadFile(counterFile)
	if err != nil || len(calls) != 8 {
		t.Fatalf("expected 8 npm subprocess calls after symlinked npm cache hit, got %d (%q), err=%v", len(calls), string(calls), err)
	}
}
