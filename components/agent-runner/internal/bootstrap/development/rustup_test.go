package development

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func rustupSeed(t *testing.T) string {
	t.Helper()
	seed := t.TempDir()
	bin := filepath.Join(seed, "toolchains", "bundled", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string]string{
		filepath.Join(seed, "settings.toml"): "default_toolchain = \"bundled\"\n",
		filepath.Join(bin, "rustc"):          "#!/bin/sh\necho bundled-rustc\n",
	} {
		if err := os.WriteFile(path, []byte(content), 0o555); err != nil {
			t.Fatal(err)
		}
	}
	return seed
}

func TestDevelopmentRustupMigratesLegacyAndEmptyHomes(t *testing.T) {
	for _, configured := range []string{"", bundledRustupHome, bundledRustupHome + "/", "persistent"} {
		t.Run(configured, func(t *testing.T) {
			home, seed := t.TempDir(), rustupSeed(t)
			target := filepath.Join(home, ".rustup")
			if configured == "persistent" {
				configured = target
				if err := os.Mkdir(target, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			environment := map[string]string{"RUSTUP_HOME": configured}
			lookup := func(key string) (string, bool) { value, ok := environment[key]; return value, ok }
			setenv := func(key, value string) error { environment[key] = value; return nil }
			if err := prepareDevelopmentRustup(home, seed, lookup, setenv); err != nil {
				t.Fatal(err)
			}
			if environment["RUSTUP_HOME"] != target {
				t.Fatalf("Rustup still uses %q", environment["RUSTUP_HOME"])
			}
			compiler := filepath.Join(target, "toolchains", "bundled", "bin", "rustc")
			info, err := os.Stat(compiler)
			if err != nil || info.Mode()&0o100 == 0 {
				t.Fatalf("compiler executable was not preserved: %v, %v", info, err)
			}
			// 用户可更新复制后的文件；写用户副本不能改动只读镜像种子。
			if err := os.WriteFile(compiler, []byte("user compiler"), 0o755); err != nil {
				t.Fatal(err)
			}
			settings := filepath.Join(target, "settings.toml")
			if err := os.WriteFile(settings, []byte("default_toolchain = \"nightly\"\n[overrides]\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := prepareDevelopmentRustup(home, seed, lookup, setenv); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(settings)
			if err != nil || string(got) != "default_toolchain = \"nightly\"\n[overrides]\n" {
				t.Fatalf("restart overwrote user settings: %q, %v", got, err)
			}
			original, err := os.ReadFile(filepath.Join(seed, "toolchains", "bundled", "bin", "rustc"))
			if err != nil || string(original) != "#!/bin/sh\necho bundled-rustc\n" {
				t.Fatalf("seed changed: %q, %v", original, err)
			}
		})
	}
}

func TestDevelopmentRustupPreservesUserManagedHomes(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	target := filepath.Join(home, ".rustup")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "user-file"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := seedDevelopmentRustup("/missing-seed", target); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(target, "settings.toml")); !os.IsNotExist(err) {
		t.Fatalf("user-managed home was initialized: %v", err)
	}
	lookup := func(string) (string, bool) { return "/custom/rustup", true }
	if err := prepareDevelopmentRustup(home, "/missing-seed", lookup, func(string, string) error {
		t.Fatal("custom path must not be replaced")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestDevelopmentRustupMigratesLegacySeedSymlink(t *testing.T) {
	t.Parallel()
	home, seed := t.TempDir(), rustupSeed(t)
	target := filepath.Join(home, ".rustup")
	if err := os.Symlink(seed, target); err != nil {
		t.Fatal(err)
	}
	if err := seedDevelopmentRustup(seed, target); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(target)
	if err != nil || !info.IsDir() {
		t.Fatalf("legacy link was not replaced by a writable copy: %v, %v", info, err)
	}
	if _, err := os.Stat(filepath.Join(seed, "settings.toml")); err != nil {
		t.Fatalf("image seed was removed: %v", err)
	}
}

func TestDevelopmentRustupPreservesCustomSymlink(t *testing.T) {
	t.Parallel()
	home, custom := t.TempDir(), t.TempDir()
	target := filepath.Join(home, ".rustup")
	if err := os.Symlink(custom, target); err != nil {
		t.Fatal(err)
	}
	if err := seedDevelopmentRustup("/missing-seed", target); err != nil {
		t.Fatal(err)
	}
	link, err := os.Readlink(target)
	if err != nil || link != custom {
		t.Fatalf("custom Rustup symlink changed: %q, %v", link, err)
	}
}

func TestDevelopmentRustupCopyFailureDoesNotPublishAndCanRetry(t *testing.T) {
	t.Parallel()
	home, seed := t.TempDir(), rustupSeed(t)
	target := filepath.Join(home, ".rustup")
	// 特殊文件不是工具链内容，在已复制部分文件后注入确定性的复制失败。
	bad := filepath.Join(seed, "unsupported-fifo")
	if err := syscall.Mkfifo(bad, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := seedDevelopmentRustup(seed, target); err == nil {
		t.Fatal("copy failure was swallowed")
	}
	entries, err := os.ReadDir(home)
	if err != nil || len(entries) != 0 {
		t.Fatalf("failed copy left published or staging state: %v, %v", entries, err)
	}
	if err := os.Remove(bad); err != nil {
		t.Fatal(err)
	}
	if err := seedDevelopmentRustup(seed, target); err != nil {
		t.Fatalf("retry failed: %v", err)
	}
}

func TestDevelopmentRustupReportsInvalidDestinationAndExportFailure(t *testing.T) {
	t.Parallel()
	home, seed := t.TempDir(), rustupSeed(t)
	target := filepath.Join(home, ".rustup")
	if err := os.WriteFile(target, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := seedDevelopmentRustup(seed, target); err == nil {
		t.Fatal("invalid destination was accepted")
	}
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	want := errors.New("export failed")
	err := prepareDevelopmentRustup(home, seed, func(string) (string, bool) { return "", false }, func(string, string) error { return want })
	if !errors.Is(err, want) {
		t.Fatalf("lost export error: %v", err)
	}
}
