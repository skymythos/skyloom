package project

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// 从真实 open 入口断言仓库成为 workspace root，防止回到无法发现两层下 Cargo.toml 的 folder 模式。
func TestProjectIDEOpenUsesRepositoryWorkspace(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"pole-client-rust", "pole-control-plane", ".incomplete"} {
		if err := os.MkdirAll(filepath.Join(root, "repositories", name), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "repositories", "pole-client-rust", "Cargo.toml"), []byte("[package]\nname='example'\nversion='0.1.0'\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "repositories", "external")); err != nil {
		t.Fatal(err)
	}
	launcher := &projectIDEFakeLauncher{}
	host, err := NewProjectIDEHost(t.Context(), "owner", 7, projectIDETestDirectory(t), projectIDETestDirectory(t), func(context.Context, string, string, string) (string, error) { return root, nil }, launcher, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = host.Close() })
	opened := projectIDERequest(t, host, http.MethodPost, ProjectIDEPrefix+"workspace/conversations/conversation/open", nil)
	if opened.Code != http.StatusCreated {
		t.Fatalf("open: %d %s", opened.Code, opened.Body.String())
	}
	var response struct{ LaunchPath, RootPath string }
	if err := json.Unmarshal(opened.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	launch, err := url.Parse(response.LaunchPath)
	if err != nil {
		t.Fatal(err)
	}
	workspace := launch.Query().Get("workspace")
	if workspace == "" || launch.Query().Has("folder") {
		t.Fatalf("IDE must open a multi-root workspace: %s", response.LaunchPath)
	}
	if response.RootPath != root {
		t.Fatalf("project scope changed: %s", response.RootPath)
	}
	if filepath.Dir(workspace) == root {
		t.Fatal("managed workspace must not modify project files")
	}
	raw, err := os.ReadFile(workspace)
	if err != nil {
		t.Fatal(err)
	}
	var document struct{ Folders []struct{ Name, Path string } }
	if err := json.Unmarshal(raw, &document); err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, folder := range document.Folders {
		paths = append(paths, folder.Path)
	}
	want := []string{root, filepath.Join(root, "repositories", "pole-client-rust"), filepath.Join(root, "repositories", "pole-control-plane")}
	if !reflect.DeepEqual(paths, want) {
		t.Fatalf("workspace roots = %v, want %v", paths, want)
	}
	// 每个独立仓库现在是 LSP root；用户提供的 Cargo.toml 无需 Rust 专属补丁即可被发现。
	if _, err := os.Stat(filepath.Join(paths[1], "Cargo.toml")); err != nil {
		t.Fatal(err)
	}
	config := launcher.configs[0]
	if config.WorkspaceFile != workspace {
		t.Fatalf("launcher workspace = %q, browser workspace = %q", config.WorkspaceFile, workspace)
	}
	if config.Root != root {
		t.Fatal("process working directory changed")
	}
	for _, value := range []string{"FUSION_PROJECT_IDE_ROOT=" + root, "FUSION_PROJECT_IDE_WORKSPACE_FILE=" + workspace} {
		found := false
		for _, env := range config.Environment {
			if env == value {
				found = true
			}
		}
		if !found {
			t.Fatalf("missing environment %s", value)
		}
	}
}

func TestProjectIDEWorkspacePreservesUserConfiguration(t *testing.T) {
	base, root := t.TempDir(), t.TempDir()
	workspace, err := prepareProjectIDEWorkspace(projectIDEStateTestRoot(t, base), root)
	if err != nil {
		t.Fatal(err)
	}
	// VS Code 写入 JSONC；服务端不得重新序列化并丢弃注释、settings 或额外 folder。
	custom := []byte("{\n// personal settings\n\"folders\": [{\"path\": \"/custom\"}],\n\"settings\": {\"editor.fontSize\": 17},\n}\n")
	if err := os.WriteFile(workspace, custom, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := prepareProjectIDEWorkspace(projectIDEStateTestRoot(t, base), root); err != nil {
		t.Fatal(err)
	}
	actual, err := os.ReadFile(workspace)
	if err != nil || string(actual) != string(custom) {
		t.Fatalf("user workspace changed: %s (%v)", actual, err)
	}
}

func TestProjectIDEWorkspaceEmptyAndUnsafeDirectories(t *testing.T) {
	t.Run("empty project", func(t *testing.T) {
		root := t.TempDir()
		workspace, err := prepareProjectIDEWorkspace(projectIDEStateTestRoot(t, t.TempDir()), root)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(workspace)
		if err != nil {
			t.Fatal(err)
		}
		var doc struct{ Folders []projectIDEFolder }
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		if len(doc.Folders) != 1 || doc.Folders[0].Path != root {
			t.Fatalf("empty workspace = %s", raw)
		}
	})
	t.Run("repositories symlink", func(t *testing.T) {
		root, base := t.TempDir(), t.TempDir()
		if err := os.Symlink(t.TempDir(), filepath.Join(root, "repositories")); err != nil {
			t.Fatal(err)
		}
		if _, err := prepareProjectIDEWorkspace(projectIDEStateTestRoot(t, base), root); err == nil {
			t.Fatal("symlink accepted")
		}
		if _, err := os.Stat(filepath.Join(base, "project.code-workspace")); !os.IsNotExist(err) {
			t.Fatalf("failed initialization published workspace: %v", err)
		}
	})
	t.Run("workspace symlink", func(t *testing.T) {
		root, base := t.TempDir(), t.TempDir()
		if err := os.Symlink(filepath.Join(root, "user.json"), filepath.Join(base, "project.code-workspace")); err != nil {
			t.Fatal(err)
		}
		if _, err := prepareProjectIDEWorkspace(projectIDEStateTestRoot(t, base), root); err == nil {
			t.Fatal("symlink accepted")
		}
	})
	t.Run("repositories is file", func(t *testing.T) {
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, "repositories"), []byte("not a directory"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := prepareProjectIDEWorkspace(projectIDEStateTestRoot(t, t.TempDir()), root); err == nil {
			t.Fatal("invalid repositories accepted")
		}
	})
}
