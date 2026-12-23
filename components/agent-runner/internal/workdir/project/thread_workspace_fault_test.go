package project

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	conversations "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/processes"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func assertRegisteredWorktreesExist(t *testing.T, thread api.Thread) {
	t.Helper()
	for _, repo := range thread.Repositories {
		if _, err := os.Stat(repo.WorktreePath); err != nil {
			t.Fatalf("registered worktree removed: %s: %v", repo.Name, err)
		}
	}
}

func TestThreadManifestCorruptionNeverAdoptsOrDeletesOtherDirectories(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		corrupt func(*threadManifest)
	}{
		{"other identity", func(m *threadManifest) { m.Thread.ID = "other-thread" }},
		{"mutable project root", func(m *threadManifest) { m.Thread.RootPath = m.Thread.Context.Project.RootPath }},
		{"missing removal journal", func(m *threadManifest) { m.Removed = nil }},
		{"outside worktree", func(m *threadManifest) { m.Thread.Repositories[0].WorktreePath = m.Thread.Context.Project.RootPath }},
		{"invalid frozen commit", func(m *threadManifest) { m.Thread.Repositories[0].Head = "HEAD" }},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			workspace, seed := threadWorkspaceFixture(t, "repo-a")
			thread := preparedThread(t, workspace, seed)
			manifest, err := workspace.readManifest(thread)
			if err != nil {
				t.Fatal(err)
			}
			test.corrupt(&manifest)
			content, err := json.Marshal(manifest)
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(filepath.Join(workspace.stateRoot(thread), "manifest.json"), content, 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err = workspace.Prepare(t.Context(), thread); !errors.Is(err, conversations.ErrConflict) {
				t.Fatalf("corrupt prepare=%v", err)
			}
			if _, err = workspace.Cleanup(t.Context(), thread, true); !errors.Is(err, conversations.ErrConflict) {
				t.Fatalf("corrupt cleanup=%v", err)
			}
			assertRegisteredWorktreesExist(t, thread)
		})
	}
}

func TestThreadMissingOrMalformedManifestCannotTurnIntoDestructiveCleanup(t *testing.T) {
	t.Parallel()
	for _, content := range []string{"", "{broken"} {
		t.Run(content, func(t *testing.T) {
			workspace, seed := threadWorkspaceFixture(t, "repo-a")
			thread := preparedThread(t, workspace, seed)
			name := filepath.Join(workspace.stateRoot(thread), "manifest.json")
			original, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			if content == "" {
				err = os.Remove(name)
			} else {
				err = os.WriteFile(name, []byte(content), 0o600)
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err = workspace.Cleanup(t.Context(), thread, true); err == nil {
				t.Fatal("missing or malformed registry accepted")
			}
			assertRegisteredWorktreesExist(t, thread)
			if err = os.WriteFile(name, original, 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err = workspace.Cleanup(t.Context(), thread, false); err != nil {
				t.Fatalf("registry recovery=%v", err)
			}
		})
	}
}

func TestThreadCreationMustPersistRegistrationBeforeCreatingWorktree(t *testing.T) {
	t.Parallel()
	workspace, seed := threadWorkspaceFixture(t, "repo-a")
	state, err := workspace.openState(seed, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = state.Close() }()
	if err = state.Mkdir("manifest.tmp", 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err = workspace.Prepare(t.Context(), seed); err == nil {
		t.Fatal("unwritable manifest accepted")
	}
	if _, err = os.Stat(workspace.threadRoot(seed)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("worktree created before durable registration")
	}
	if err = state.Remove("manifest.tmp"); err != nil {
		t.Fatal(err)
	}
	preparedThread(t, workspace, seed)
}

func TestThreadPreparationRejectsSymlinkedRootAndScopeWithoutWritingOutside(t *testing.T) {
	t.Parallel()
	for _, scope := range []string{"root", "repositories"} {
		t.Run(scope, func(t *testing.T) {
			workspace, seed := threadWorkspaceFixture(t, "repo-a")
			outside := t.TempDir()
			link := filepath.Join(workspace.root, "threads")
			if scope != "root" {
				if err := os.MkdirAll(workspace.threadRoot(seed), 0o750); err != nil {
					t.Fatal(err)
				}
				link = filepath.Join(workspace.threadRoot(seed), scope)
			}
			if err := os.Symlink(outside, link); err != nil {
				t.Fatal(err)
			}
			if _, err := workspace.Prepare(t.Context(), seed); err == nil {
				t.Fatal("symlinked workspace accepted")
			}
			entries, err := os.ReadDir(outside)
			if err != nil || len(entries) != 0 {
				t.Fatalf("outside directory changed: %v %v", entries, err)
			}
		})
	}
}

func TestThreadPreparationResumesAfterInputDestinationConflict(t *testing.T) {
	t.Parallel()
	workspace, seed := threadWorkspaceFixture(t, "repo-a")
	if _, err := workspace.loadOrPlan(t.Context(), seed); err != nil {
		t.Fatal(err)
	}
	conflict := filepath.Join(workspace.threadRoot(seed), "inputs", "brief.md")
	if err := os.MkdirAll(conflict, 0o750); err != nil {
		t.Fatal(err)
	}
	if _, err := workspace.Prepare(t.Context(), seed); err == nil {
		t.Fatal("input destination directory overwritten")
	}
	if err := os.Remove(conflict); err != nil {
		t.Fatal(err)
	}
	thread := preparedThread(t, workspace, seed)
	content, err := os.ReadFile(filepath.Join(thread.RootPath, "inputs", "brief.md"))
	if err != nil || string(content) != "frozen brief" {
		t.Fatalf("recovered input=%s %v", content, err)
	}
}

func TestThreadQuiesceUnprovenFailureDoesNotMasqueradeAsSafeConflict(t *testing.T) {
	t.Parallel()
	workspace, seed := threadWorkspaceFixture(t, "repo-a")
	thread := preparedThread(t, workspace, seed)
	workspace.SetQuiesce(func(context.Context, string, string, bool) (func(), error) { return nil, processes.ErrUnavailable })
	if _, err := workspace.Cleanup(t.Context(), thread, false); !errors.Is(err, processes.ErrUnavailable) || errors.Is(err, conversations.ErrConflict) {
		t.Fatalf("unproven quiesce=%v", err)
	}
	assertRegisteredWorktreesExist(t, thread)
	workspace.SetQuiesce(func(context.Context, string, string, bool) (func(), error) { return nil, processes.ErrBusy })
	if _, err := workspace.Cleanup(t.Context(), thread, false); !errors.Is(err, conversations.ErrConflict) {
		t.Fatalf("busy preflight=%v", err)
	}
}
