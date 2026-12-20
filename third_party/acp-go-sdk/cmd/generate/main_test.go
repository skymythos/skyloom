package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestGenerate_FixedSnapshotsReproduceCheckedInFiles(t *testing.T) {
	root, err := findRepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	for iteration := 0; iteration < 2; iteration++ {
		out := t.TempDir()
		if err := generate(filepath.Join(root, "schema"), out); err != nil {
			t.Fatal(err)
		}
		paths, err := filepath.Glob(filepath.Join(out, "*_gen.go"))
		if err != nil || len(paths) != 5 {
			t.Fatalf("generated paths = %v, %v", paths, err)
		}
		for _, path := range paths {
			want, err := os.ReadFile(filepath.Join(root, filepath.Base(path)))
			if err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(got, want) {
				t.Fatalf("non-reproducible generation: %s, %v", path, err)
			}
		}
	}
}

func TestCommand_HelpAndInvalidArguments(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"--unknown"}, {"extra"}, {"--schema", t.TempDir()}} {
		command := newCommand()
		command.SetOut(&bytes.Buffer{})
		command.SetErr(&bytes.Buffer{})
		command.SetArgs(args)
		err := command.Execute()
		if (err == nil) != (args[0] == "--help") {
			t.Fatalf("args %v returned %v", args, err)
		}
	}
}
