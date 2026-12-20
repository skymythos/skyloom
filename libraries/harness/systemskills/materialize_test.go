package systemskills

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
)

func TestInstalledCodeGraphHelperBuildsRealIndex(t *testing.T) {
	if _, err := exec.LookPath("codegraph"); err != nil {
		t.Skip("CodeGraph CLI unavailable")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("Python unavailable")
	}
	home, repository := t.TempDir(), t.TempDir()
	if err := Install(home, "codex"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repository, "entry.ts"), []byte("export function entry() { return 42; }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, "python3", filepath.Join(home, "skills", "skymythos-codegraph", "scripts", "ensure_index.py"), repository)
	command.Env = append(os.Environ(), "CODEGRAPH_TELEMETRY=0")
	output, err := command.CombinedOutput()
	if err != nil || !strings.Contains(string(output), `"complete"`) {
		t.Fatalf("real CodeGraph helper: %s %v", output, err)
	}
}

func TestPrepareHomeInstallsDefaultsWithoutSelectionAndPreservesInstructions(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".codex", "AGENTS.md"), []byte("用户已有约定"), 0o600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := PrepareHome(home); err != nil {
			t.Fatal(err)
		}
	}
	for _, cli := range []string{".codex", ".claude", filepath.Join(".pi", "agent"), ".dsh", ".qwen"} {
		if _, err := os.Lstat(filepath.Join(home, cli, "skills", "lark-shared")); !os.IsNotExist(err) {
			t.Fatalf("Lark Skill installed without a managed connection in %s: %v", cli, err)
		}
	}
	for range 2 {
		if err := PrepareHomeWithLark(home, "codex"); err != nil {
			t.Fatal(err)
		}
	}
	for _, cli := range []string{".codex", ".claude", filepath.Join(".pi", "agent"), ".dsh", ".qwen"} {
		for _, name := range []string{"skymythos-codegraph", "skymythos-kg-query", "skymythos-platform-cli", "skymythos-connector-authorization"} {
			content, err := os.ReadFile(filepath.Join(home, cli, "skills", name, "SKILL.md"))
			if err != nil || !strings.Contains(string(content), "name: "+name) {
				t.Fatalf("%s/%s: %s %v", cli, name, content, err)
			}
		}
		for _, name := range []string{"lark-shared", "lark-calendar"} {
			if _, err := os.ReadFile(filepath.Join(home, cli, "skills", name, "SKILL.md")); !os.IsNotExist(err) {
				t.Fatalf("official lark skill should not be materialized on disk in %s/%s: %v", cli, name, err)
			}
		}
		info, err := os.Stat(filepath.Join(home, cli, "skills", "skymythos-codegraph", "scripts", "ensure_index.py"))
		if err != nil || info.Mode().Perm() != 0o700 {
			t.Fatalf("script mode: %v %v", info, err)
		}
		instructionFile := "AGENTS.md"
		if cli == ".claude" {
			instructionFile = "CLAUDE.md"
		}
		instructions, err := os.ReadFile(filepath.Join(home, cli, instructionFile))
		if err != nil {
			t.Fatal(err)
		}
		for _, expected := range []string{
			"lark_skill_read",
			"skills/skymythos-connector-authorization/SKILL.md",
			"lark_connections_list",
			"SkyMythos 代码交付执行规则",
			"独立 git worktree",
			"allow_commit_and_push",
			"fetch 失败",
			"command -v playwright",
			"mkdir -p artifacts",
			"timeout 45s playwright screenshot --channel chromium --viewport-size '1440,900' --timeout 15000 URL artifacts/preview.png",
			"process.env.FUSION_PLAYWRIGHT_MODULE",
			"browser.close()",
			"图像读取工具打开 artifacts/preview.png",
		} {
			if strings.Count(string(instructions), expected) != 1 {
				t.Errorf("%s missing or duplicate browser instruction %q", cli, expected)
			}
		}
	}
	content, _ := os.ReadFile(filepath.Join(home, ".codex", "AGENTS.md"))
	if !strings.Contains(string(content), "用户已有约定") || strings.Count(string(content), begin) != 1 {
		t.Fatalf("instructions: %s", content)
	}
}

func TestPrepareHomeWithLarkSelectsOnlyRequestedRuntime(t *testing.T) {
	for _, selected := range agentruntime.All() {
		t.Run(selected.RuntimeID, func(t *testing.T) {
			home := t.TempDir()
			for range 2 {
				if err := PrepareHomeWithLark(home, selected.RuntimeID); err != nil {
					t.Fatal(err)
				}
			}
			for _, candidate := range agentruntime.All() {
				for _, bundle := range Bundles() {
					path := filepath.Join(home, candidate.Home, "skills", bundle.Name, "SKILL.md")
					content, err := os.ReadFile(path)
					if strings.HasPrefix(bundle.Name, "lark-") {
						if !os.IsNotExist(err) {
							t.Errorf("disk %s contains %s: %v", candidate.RuntimeID, bundle.Name, err)
						}
						continue
					}
					if err != nil || !strings.Contains(string(content), "name: "+bundle.Name) {
						t.Errorf("%s missing %s: %v", candidate.RuntimeID, bundle.Name, err)
					}
				}
			}
		})
	}
}

func TestDefaultSkillsRejectUnownedConflictAndEscapingDirectory(t *testing.T) {
	t.Run("user skill", func(t *testing.T) {
		home := t.TempDir()
		path := filepath.Join(home, "skills", "skymythos-codegraph")
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "SKILL.md"), []byte("用户内容"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := Install(home, "codex"); err == nil {
			t.Fatal("expected conflict")
		}
		content, _ := os.ReadFile(filepath.Join(path, "SKILL.md"))
		if string(content) != "用户内容" {
			t.Fatal("user skill overwritten")
		}
	})
	t.Run("symlink", func(t *testing.T) {
		home, outside := t.TempDir(), t.TempDir()
		if err := os.Symlink(outside, filepath.Join(home, ".pi")); err != nil {
			t.Fatal(err)
		}
		if err := PrepareHome(home); err == nil {
			t.Fatal("expected unsafe directory")
		}
		entries, _ := os.ReadDir(outside)
		if len(entries) != 0 {
			t.Fatal("wrote outside Agent home")
		}
	})
}

func TestDefaultSkillsDetectModifiedSnapshot(t *testing.T) {
	home := t.TempDir()
	if err := Install(home, "codex"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, "skills", "skymythos-codegraph", "SKILL.md")
	if err := os.WriteFile(path, []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Install(home, "codex"); err == nil {
		t.Fatal("modified snapshot accepted")
	}
}

func TestPrepareHomeWithLarkDetectsModifiedOfficialSnapshot(t *testing.T) {
	home := t.TempDir()
	if err := PrepareHomeWithLark(home, "codex"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, ".codex", "skills", "skymythos-codegraph", "SKILL.md")
	if err := os.WriteFile(path, []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := PrepareHomeWithLark(home, "codex"); err == nil {
		t.Fatal("modified official Skill snapshot accepted")
	}
}

func TestInstallRestoresPrivateModesAfterVolumeRemount(t *testing.T) {
	home := t.TempDir()
	if err := PrepareHomeWithLark(home, "codex"); err != nil {
		t.Fatal(err)
	}
	for _, bundle := range DefaultBundles() {
		for _, file := range bundle.Files {
			path := filepath.Join(home, ".codex", "skills", bundle.Name, file.Path)
			mode := os.FileMode(0o660)
			if file.Executable {
				mode = 0o770
			}
			if err := os.Chmod(path, mode); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := PrepareHomeWithLark(home, "codex"); err != nil {
		t.Fatalf("volume remount: %v", err)
	}
	for _, bundle := range DefaultBundles() {
		for _, file := range bundle.Files {
			info, err := os.Stat(filepath.Join(home, ".codex", "skills", bundle.Name, file.Path))
			mode := os.FileMode(0o600)
			if file.Executable {
				mode = 0o700
			}
			if err != nil || info.Mode().Perm() != mode {
				t.Fatalf("private mode not restored: %v %v", info, err)
			}
		}
	}
}
