package project

import (
	"context"
	"errors"
	conversations "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"os"
	"path/filepath"
	"testing"
)

func purgeDirectoryFixture(t *testing.T) (*ProjectPurger, conversations.ProjectPurgePlan) {
	t.Helper()
	root := t.TempDir()
	p := &ProjectPurger{Root: root, Quiesce: func(context.Context, conversations.ProjectPurgePlan) (func(), error) { return func() {}, nil }, PurgeNative: func(context.Context, string, string) error { return nil }, PurgeIDE: func(context.Context, string, string) error { return nil }}
	plan := conversations.ProjectPurgePlan{Directories: map[string]string{}, Project: api.Project{ID: "project", WorkspaceID: "workspace", RootPath: filepath.Join(root, "projects", "workspace", "project")}, Conversations: []string{"main", "child"}}
	return p, plan
}
func TestProjectPurgerRemovesOnlyOwnedFilesAndResumesIsolation(t *testing.T) {
	t.Parallel()
	p, plan := purgeDirectoryFixture(t)
	for _, path := range p.paths(plan) {
		directory := filepath.Join(p.Root, path)
		if err := os.MkdirAll(directory, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(directory, "private.txt"), []byte("private"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "keep"), []byte("remote substitute"), 0600); err != nil {
		t.Fatal(err)
	}
	// 仓库内的symlink只被unlink，不跟随到其他本地目录。
	if err := os.Symlink(outside, filepath.Join(plan.Project.RootPath, "linked")); err != nil {
		t.Fatal(err)
	}
	if err := p.Prepare(t.Context(), plan); err != nil {
		t.Fatal(err)
	}
	// 模拟进程在同父原子rename后重启，原命令应继续清理隔离目录。
	original := filepath.Join(p.Root, p.paths(plan)[0])
	isolated := filepath.Join(filepath.Dir(original), ".fusion-purge-"+filepath.Base(original))
	if err := os.Rename(original, isolated); err != nil {
		t.Fatal(err)
	}
	if err := p.Remove(t.Context(), plan); err != nil {
		t.Fatal(err)
	}
	for _, path := range p.paths(plan) {
		if _, err := os.Stat(filepath.Join(p.Root, path)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("retained %s: %v", path, err)
		}
	}
	if _, err := os.Stat(isolated); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("isolated retained: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outside, "keep")); err != nil {
		t.Fatalf("outside touched: %v", err)
	}
	if err := p.Remove(t.Context(), plan); err != nil {
		t.Fatalf("replay: %v", err)
	}
}
func TestProjectPurgerRejectsExplicitAndSymlinkedRoot(t *testing.T) {
	t.Parallel()
	p, plan := purgeDirectoryFixture(t)
	plan.Project.RootPath = t.TempDir()
	if err := p.Prepare(t.Context(), plan); !errors.Is(err, conversations.ErrConflict) {
		t.Fatalf("explicit %v", err)
	}
	plan.Project.RootPath = filepath.Join(p.Root, "projects", "workspace", "project")
	if err := os.MkdirAll(filepath.Dir(plan.Project.RootPath), 0700); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, plan.Project.RootPath); err != nil {
		t.Fatal(err)
	}
	if err := p.Prepare(t.Context(), plan); err == nil {
		t.Fatal("symlink accepted")
	}
}
func TestProjectPurgerRejectsBusyBeforeAnyRemoval(t *testing.T) {
	t.Parallel()
	p, plan := purgeDirectoryFixture(t)
	if err := os.MkdirAll(plan.Project.RootPath, 0700); err != nil {
		t.Fatal(err)
	}
	p.Quiesce = func(context.Context, conversations.ProjectPurgePlan) (func(), error) {
		return nil, conversations.ErrActive
	}
	if err := p.Remove(t.Context(), plan); !errors.Is(err, conversations.ErrActive) {
		t.Fatal(err)
	}
	if _, err := os.Stat(plan.Project.RootPath); err != nil {
		t.Fatalf("removed busy project: %v", err)
	}
}

func TestProjectPurgerCanceledAdmissionDoesNotWaitForFileRequest(t *testing.T) {
	t.Parallel()
	p, plan := purgeDirectoryFixture(t)
	p.Gate = &ProjectPurgeGate{}
	release, err := p.Gate.read(t.Context(), projectPurgeScope{workspace: plan.Project.WorkspaceID, project: plan.Project.ID})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := p.ReservePurge(ctx, plan.Project.WorkspaceID, plan.Project.ID); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled gate %v", err)
	}
}

func TestProjectPurgerCleansThreadArchivesAndEditorReceipts(t *testing.T) {
	t.Parallel()
	p, plan := purgeDirectoryFixture(t)
	editor, err := OpenWorkspaceEditor(t.Context(), p.Root, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = editor.Close() }()
	p.Editor = editor
	p.Gate = &ProjectPurgeGate{}
	release, err := p.ReservePurge(t.Context(), plan.Project.WorkspaceID, plan.Project.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	plan.Threads = []api.Thread{{ID: "child", Kind: "work", WorkspaceID: "workspace", ProjectID: "project", RootPath: filepath.Join(p.Root, "threads", "workspace", "project", "child")}, {ID: "main", Kind: "discussion"}}
	for _, path := range append(p.paths(plan), filepath.Join("threads", "workspace", "project", "child")) {
		if err = os.MkdirAll(filepath.Join(p.Root, path), 0700); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(p.Root, path, "private"), []byte("private"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ideCalls := []string{}
	p.PurgeIDE = func(_ context.Context, _, root string) error {
		if root == "" {
			t.Fatal("discussion sent empty IDE root")
		}
		ideCalls = append(ideCalls, root)
		return nil
	}
	if err = p.Prepare(t.Context(), plan); err != nil {
		t.Fatal(err)
	}
	if err = p.Remove(t.Context(), plan); err != nil {
		t.Fatal(err)
	}
	if len(ideCalls) != 2 {
		t.Fatalf("IDE cleanup roots %v", ideCalls)
	}
	if err = editor.Close(); err != nil {
		t.Fatal(err)
	}
	if err = p.Remove(t.Context(), plan); err == nil {
		t.Fatal("closed editor cleanup accepted")
	}
}
func TestProjectPurgerPreflightAndRuntimeFailuresPreserveDirectories(t *testing.T) {
	t.Parallel()
	for _, phase := range []string{"check", "native", "ide", "capability", "canceled"} {
		t.Run(phase, func(t *testing.T) {
			p, plan := purgeDirectoryFixture(t)
			if err := os.MkdirAll(plan.Project.RootPath, 0700); err != nil {
				t.Fatal(err)
			}
			injected := errors.New("injected runtime refusal")
			switch phase {
			case "check":
				p.Check = func(context.Context, conversations.ProjectPurgePlan) error { return injected }
				if err := p.Prepare(t.Context(), plan); !errors.Is(err, injected) {
					t.Fatal(err)
				}
				return
			case "native":
				p.PurgeNative = func(context.Context, string, string) error { return injected }
			case "ide":
				p.PurgeIDE = func(context.Context, string, string) error { return injected }
			case "capability":
				p.PurgeNative = nil
			case "canceled":
				ctx, cancel := context.WithCancel(t.Context())
				cancel()
				if err := p.Remove(ctx, plan); !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
				return
			}
			if phase != "capability" {
				if err := p.Prepare(t.Context(), plan); err != nil {
					t.Fatal(err)
				}
			}
			if err := p.Remove(t.Context(), plan); err == nil {
				t.Fatal("runtime refusal ignored")
			}
			if _, err := os.Stat(plan.Project.RootPath); err != nil {
				t.Fatalf("refusal removed directory %v", err)
			}
		})
	}
}
func TestProjectPurgerRejectsReplacedSourceAndConflictingIsolation(t *testing.T) {
	t.Parallel()
	for _, replace := range []bool{false, true} {
		t.Run(map[bool]string{false: "collision", true: "source-replaced"}[replace], func(t *testing.T) {
			p, plan := purgeDirectoryFixture(t)
			if err := os.MkdirAll(plan.Project.RootPath, 0700); err != nil {
				t.Fatal(err)
			}
			if err := p.Prepare(t.Context(), plan); err != nil {
				t.Fatal(err)
			}
			if replace {
				if err := os.Rename(plan.Project.RootPath, plan.Project.RootPath+"-old"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(plan.Project.RootPath, 0700); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.Mkdir(filepath.Join(filepath.Dir(plan.Project.RootPath), ".fusion-purge-project"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			keep := filepath.Join(plan.Project.RootPath, "keep")
			if err := os.WriteFile(keep, []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := p.Remove(t.Context(), plan); err == nil {
				t.Fatal("replacement/collision accepted")
			}
			if _, err := os.Stat(keep); err != nil {
				t.Fatalf("replacement removed %v", err)
			}
		})
	}
}
func TestProjectPurgerMissingDirectoriesAndInvalidScope(t *testing.T) {
	t.Parallel()
	p, plan := purgeDirectoryFixture(t)
	if err := p.Prepare(t.Context(), plan); err != nil {
		t.Fatal(err)
	}
	if err := p.Remove(t.Context(), plan); err != nil {
		t.Fatal(err)
	}
	invalid := plan
	invalid.Project.ID = "../escape"
	if err := p.Prepare(t.Context(), invalid); err == nil {
		t.Fatal("invalid project scope accepted")
	}
	invalid = plan
	invalid.Conversations = []string{"../escape"}
	if err := p.Prepare(t.Context(), invalid); err == nil {
		t.Fatal("invalid conversation scope accepted")
	}
	if err := p.captureDirectoryIdentities(conversations.ProjectPurgePlan{Project: plan.Project}); err == nil {
		t.Fatal("missing persistent identity map accepted")
	}
	if err := purgePathCheck(p.Root, "../escape"); err == nil {
		t.Fatal("escaped purge path accepted")
	}
}
