package project

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir/safefs"
)

func TestFileCommandsRejectStaleRevisionWithoutWriterSupervisor(t *testing.T) {
	t.Parallel()
	_, handler, _, control := editTestWorkspace(t)
	created := assertEditPhase(t, submitTestEdit(t, handler, control, "direct-create", "create", "file", "", "before", ""), "completed", "")
	assertEditPhase(t, submitTestEdit(t, handler, control, "direct-write", "write", "file", created.Revision, "after", ""), "completed", "")
	assertEditPhase(t, submitTestEdit(t, handler, control, "stale-write", "write", "file", created.Revision, "stale", ""), "rejected", "file_changed")
}

func TestBusinessReadDiffAndEditRejectInternalAliases(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	if err := os.Mkdir(filepath.Join(directory, ".fusion"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, ".fusion", "secret"), []byte("managed secret"), 0600); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{"parent": ".fusion", "leaf": ".fusion/secret"} {
		if err := os.Symlink(target, filepath.Join(directory, name)); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	for _, name := range []string{"parent/secret", "leaf", ".fusion/secret", ".git/config"} {
		if _, err := readWorkspaceFile(root, name, 0, 64); err == nil {
			t.Fatalf("read alias %s", name)
		}
		if _, _, err := readRepositoryFile(root, name); err == nil {
			t.Fatalf("diff alias %s", name)
		}
	}
	list, err := listWorkspaceFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Files) != 0 {
		t.Fatalf("management or aliases leaked: %+v", list.Files)
	}
}

// 固定父FD后将业务父目录替换为管理目录/根外symlink，提交必须拒绝并保留目标内容。
func TestEditCommitRejectsReplacedParentsWithoutFollowingSymlinks(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"write", "delete", "rename"} {
		t.Run(action, func(t *testing.T) {
			directory := t.TempDir()
			outside := t.TempDir()
			for _, name := range []string{"from", "to", ".fusion"} {
				if err := os.Mkdir(filepath.Join(directory, name), 0700); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(directory, "from", "file"), []byte("before"), 0600); err != nil {
				t.Fatal(err)
			}
			for _, target := range []string{filepath.Join(directory, ".fusion"), outside} {
				if err := os.WriteFile(filepath.Join(target, "file"), []byte("secret"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			root, err := safefs.Open(directory)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = root.Close() }()
			intent := fileIntent{Action: action, Path: "from/file"}
			if action == "rename" {
				intent.Destination = "to/file"
			}
			if err := root.Pin(intent.Path, intent.Destination); err != nil {
				t.Fatal(err)
			}
			before, err := inspectEvidence(root, intent)
			if err != nil {
				t.Fatal(err)
			}
			temp, prepared := "", fileObject{}
			if action == "write" {
				temp, prepared, _, err = prepareEditObject(root, intent, []byte("after"), "from/temp")
				if err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Rename(filepath.Join(directory, "from"), filepath.Join(directory, "original")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(directory, ".fusion"), filepath.Join(directory, "from")); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(filepath.Join(directory, "to"), filepath.Join(directory, "original-to")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, filepath.Join(directory, "to")); err != nil {
				t.Fatal(err)
			}
			if _, err := commitEditObject(root, intent, temp, nil, before, plannedEvidence(intent, before, prepared)); err == nil {
				t.Fatal("accepted substituted parent")
			}
			for _, target := range []string{filepath.Join(directory, ".fusion"), outside} {
				data, err := os.ReadFile(filepath.Join(target, "file"))
				if err != nil || string(data) != "secret" {
					t.Fatal(string(data), err)
				}
			}
		})
	}
}

func TestReconcileDoesNotFollowReplacedParent(t *testing.T) {
	t.Parallel()
	directory, handler, _, control := editTestWorkspace(t)
	base := filepath.Join(directory, "sessions", "workspace-1", "chat-conversation-1", "inputs")
	if err := os.Mkdir(filepath.Join(base, "parent"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "parent", "file"), []byte("before"), 0600); err != nil {
		t.Fatal(err)
	}
	receipt := unknownTestReceipt(t, handler, control, fileIntent{Scope: "inputs", Action: "delete", Path: "parent/file"}, func(_ *os.Root, before fileEvidence) fileEvidence { return before })
	if err := os.Rename(filepath.Join(base, "parent"), filepath.Join(base, "original")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(directory, filepath.Join(base, "parent")); err != nil {
		t.Fatal(err)
	}
	request := map[string]any{"workspaceId": "workspace-1", "conversationId": "chat-conversation-1", "clientId": "client-1", "scope": "inputs", "requestId": receipt.RequestID}
	response := testEditHTTP(t, handler, http.MethodPost, "file-edit-reconcile", request)
	if response.Code == http.StatusOK {
		t.Fatal("reconciled symlink parent")
	}
	data, err := os.ReadFile(filepath.Join(base, "original", "file"))
	if err != nil || string(data) != "before" {
		t.Fatal(string(data), err)
	}
	if _, err := os.Stat(filepath.Join(base, "parent", "file")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

// 来源根消失或被alias替换时，绑定失败，不能通过规范化路径重新授权管理数据。
func TestWorkspaceRootBindingRejectsMissingAndSymlinkRoots(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	if _, root, err := openWorkspaceRoot(filepath.Join(directory, "missing")); err == nil {
		_ = root.Close()
		t.Fatal("bound missing root")
	}
	if err := os.Mkdir(filepath.Join(directory, ".fusion"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(".fusion", filepath.Join(directory, "alias")); err != nil {
		t.Fatal(err)
	}
	if _, root, err := openWorkspaceRoot(filepath.Join(directory, "alias")); err == nil {
		_ = root.Close()
		t.Fatal("bound managed alias")
	}
}

func TestClosedWorkspaceRootCannotServeFilesOrPrepareTaskScope(t *testing.T) {
	t.Parallel()
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := root.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := listWorkspaceFiles(root); err == nil {
		t.Fatal("listed closed root")
	}
	if _, err := readWorkspaceFile(root, "file", 0, 1); err == nil {
		t.Fatal("read closed root")
	}
	if err := ensureTaskFileDirectory(t.Context(), root, "nested"); err == nil {
		t.Fatal("prepared closed scope")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := ensureTaskFileDirectory(ctx, root, "nested"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := publishMaterial(root, "material", []byte("payload")); err == nil {
		t.Fatal("published into closed root")
	}
	if _, err := openMaterialFile(root, "material", nil); err == nil {
		t.Fatal("opened material in closed root")
	}
}
