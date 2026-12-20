package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSkymythosHelpAndUnknownFlag(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--help"}, "knowledge"},
		{[]string{"--help"}, "memory"},
		{[]string{"--help"}, "tasks"},
		{[]string{"--help"}, "projects"},
		{[]string{"knowledge", "--help"}, "recall"},
		{[]string{"memory", "--help"}, "read"},
		{[]string{"tasks", "--help"}, "list"},
		{[]string{"projects", "--help"}, "lookup"},
		{[]string{"import", "--help"}, "scan"},
		{[]string{"import", "scan", "--help"}, "扫描用户级指令、Skill 和 MCP 元数据并生成 ZIP"},
	} {
		var out bytes.Buffer
		cmd := newRootCommand()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(tc.args)
		if err := cmd.Execute(); err != nil {
			t.Fatalf("%v = %v", tc.args, err)
		}
		if !strings.Contains(out.String(), tc.want) {
			t.Fatalf("%v output missing %q: %s", tc.args, tc.want, out.String())
		}
	}

	removedCmd := newRootCommand()
	removedCmd.SetOut(&bytes.Buffer{})
	removedCmd.SetErr(&bytes.Buffer{})
	removedCmd.SetArgs([]string{"connector"})
	if err := removedCmd.Execute(); err == nil {
		t.Fatal("expected removed connector command to return error")
	}

	unknownCmd := newRootCommand()
	unknownCmd.SetOut(&bytes.Buffer{})
	unknownCmd.SetErr(&bytes.Buffer{})
	unknownCmd.SetArgs([]string{"--unknown-flag"})
	if err := unknownCmd.Execute(); err == nil {
		t.Fatal("expected unknown flag to return error")
	}
}

func TestSkymythosImportScan(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	codex := filepath.Join(home, ".codex")
	claude := filepath.Join(home, ".claude")
	if err := os.MkdirAll(codex, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(claude, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(codex, "AGENTS.md"), []byte("# Rule\nKeep tests fast.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", codex)
	t.Setenv("CLAUDE_CONFIG_DIR", claude)

	zipOut := filepath.Join(tmp, "skymythos-import.zip")
	var out bytes.Buffer
	cmd := newRootCommand()
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"import", "scan", "--out", zipOut})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("import scan = %v", err)
	}
	if !strings.Contains(out.String(), zipOut) {
		t.Fatalf("unexpected scan output: %s", out.String())
	}
	info, err := os.Stat(zipOut)
	if err != nil || info.Size() == 0 {
		t.Fatalf("expected non-empty zip output, err=%v info=%v", err, info)
	}
}
