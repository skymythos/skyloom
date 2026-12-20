package project

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestProjectPurgerDeletesUnpreparedThreadWithOnlyDefaultDirectory(t *testing.T) {
	t.Parallel()
	p, plan := purgeDirectoryFixture(t)
	plan.Threads = []api.Thread{{ID: "child", State: api.ThreadPreparing}}
	editor, err := OpenWorkspaceEditor(t.Context(), p.Root, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = editor.Close() }()
	p.Editor = editor
	for _, path := range p.paths(plan) {
		if err = os.MkdirAll(filepath.Join(p.Root, path), 0700); err != nil {
			t.Fatal(err)
		}
	}
	expected := filepath.Join(p.Root, "threads", "workspace", "project", "child")
	if err = os.MkdirAll(expected, 0700); err != nil {
		t.Fatal(err)
	}
	var cleaned []string
	p.PurgeIDE = func(_ context.Context, _, root string) error { cleaned = append(cleaned, root); return nil }
	if err = p.Prepare(t.Context(), plan); err != nil {
		t.Fatal(err)
	}
	if err = p.Remove(t.Context(), plan); err != nil {
		t.Fatalf("unprepared Thread deletion failed: %v", err)
	}
	if len(cleaned) != 2 || cleaned[1] != expected {
		t.Fatalf("runtime cleanup used unproven directory: %v", cleaned)
	}
	if _, err = os.Stat(expected); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unprepared Thread directory retained: %v", err)
	}
}

func TestProjectPurgerRejectsExplicitThreadDirectoryBeforeRuntimeCleanup(t *testing.T) {
	t.Parallel()
	p, plan := purgeDirectoryFixture(t)
	outside := t.TempDir()
	plan.Threads = []api.Thread{{ID: "child", RootPath: outside}}
	called := false
	p.PurgeNative = func(context.Context, string, string) error { called = true; return nil }
	if err := p.Prepare(t.Context(), plan); err == nil {
		t.Fatal("arbitrary Thread directory accepted")
	}
	if err := p.Remove(t.Context(), plan); err == nil {
		t.Fatal("arbitrary Thread directory reached permanent deletion")
	}
	if called {
		t.Fatal("runtime cleanup began before directory scope validation")
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatalf("unrelated directory changed: %v", err)
	}
}
