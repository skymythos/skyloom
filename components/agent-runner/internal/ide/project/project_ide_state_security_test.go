package project

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func projectIDEStateTestRoot(t *testing.T, base string) *os.Root {
	t.Helper()
	root, err := openProjectIDEState(base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	return root
}

func TestProjectIDEStateRejectsInvalidAnchorsAndSettings(t *testing.T) {
	parent := t.TempDir()
	file := filepath.Join(parent, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(parent, "link")
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{file, link, filepath.Join(parent, "missing", "child")} {
		if state, err := openProjectIDEState(name); err == nil {
			_ = state.Close()
			t.Fatalf("invalid state anchor accepted: %s", name)
		}
	}
	state := projectIDEStateTestRoot(t, t.TempDir())
	if err := state.MkdirAll("data/User", 0o700); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"null", "[]", "invalid"} {
		if err := state.WriteFile("data/User/settings.json", []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := writeProjectIDESettings(state); err == nil {
			t.Fatalf("invalid settings accepted: %s", value)
		}
		if raw, err := state.ReadFile("data/User/settings.json"); err != nil || string(raw) != value {
			t.Fatalf("invalid settings changed: %s %v", raw, err)
		}
	}
	if err := state.Close(); err != nil {
		t.Fatal(err)
	}
	if err := prepareProjectIDEUserState(state); err == nil {
		t.Fatal("closed user state accepted")
	}
	if err := writeProjectIDEFile(state, "file", nil, 0o600); err == nil {
		t.Fatal("closed state write accepted")
	}
	if _, err := prepareProjectIDEExtensions(state, t.TempDir()); err == nil {
		t.Fatal("closed extension state accepted")
	}
}

func TestProjectIDEStateAtomicWriteRejectsEscapingParent(t *testing.T) {
	state := projectIDEStateTestRoot(t, t.TempDir())
	private := t.TempDir()
	if err := state.Symlink(private, "outside"); err != nil {
		t.Fatal(err)
	}
	if err := writeProjectIDEFile(state, "outside/secret", []byte("changed"), 0o600); err == nil {
		t.Fatal("atomic publish escaped state root")
	}
	entries, err := os.ReadDir(state.Name())
	if err != nil || len(entries) != 1 || entries[0].Name() != "outside" {
		t.Fatalf("temporary state file leaked: %v %v", entries, err)
	}
	if entries, err := os.ReadDir(private); err != nil || len(entries) != 0 {
		t.Fatalf("private directory changed: %v %v", entries, err)
	}
}

func TestProjectIDEExtensionCopyReportsFailures(t *testing.T) {
	destination := projectIDEStateTestRoot(t, t.TempDir())
	source := projectIDEStateTestRoot(t, t.TempDir())
	if err := source.WriteFile("package.json", []byte("bundled"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, names := range [][2]string{{"missing", "target"}, {"package.json", "missing/target"}, {".", "directory"}} {
		if err := copyProjectIDEExtensionFile(destination, source, names[1], names[0]); err == nil {
			t.Fatalf("invalid extension copy accepted: %v", names)
		}
	}
	if err := source.Close(); err != nil {
		t.Fatal(err)
	}
	if err := copyProjectIDEExtensions(destination, source, ".extensions-closed"); err == nil {
		t.Fatal("closed extension source accepted")
	}
}

func TestProjectIDEStateOperationsStayOnPinnedDirectory(t *testing.T) {
	parent, private, seed := t.TempDir(), t.TempDir(), t.TempDir()
	base := filepath.Join(parent, "state")
	state := projectIDEStateTestRoot(t, base)
	if err := os.WriteFile(filepath.Join(seed, "package.json"), []byte(`{"name":"bundled"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(base, base+"-retired"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(private, base); err != nil {
		t.Fatal(err)
	}
	if err := prepareProjectIDEUserState(state); err != nil {
		t.Fatal(err)
	}
	if _, err := prepareProjectIDEWorkspace(state, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if _, err := prepareProjectIDEExtensions(state, seed); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"data/User/settings.json", "project.code-workspace", "extensions/package.json"} {
		if _, err := state.ReadFile(name); err != nil {
			t.Fatal(err)
		}
	}
	if entries, err := os.ReadDir(private); err != nil || len(entries) != 0 {
		t.Fatalf("replaced state path wrote outside pinned root: %v %v", entries, err)
	}
}

func TestProjectIDEExtensionCopyRejectsReplacedTemporaryDirectory(t *testing.T) {
	base, seed, private := t.TempDir(), t.TempDir(), t.TempDir()
	state := projectIDEStateTestRoot(t, base)
	source := projectIDEStateTestRoot(t, seed)
	if err := source.WriteFile("package.json", []byte(`{"name":"bundled"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := state.Symlink(private, ".extensions-replaced"); err != nil {
		t.Fatal(err)
	}
	if err := copyProjectIDEExtensions(state, source, ".extensions-replaced"); err == nil {
		t.Fatal("extension copy followed replaced temporary directory")
	}
	if entries, err := os.ReadDir(private); err != nil || len(entries) != 0 {
		t.Fatalf("private extension directory changed: %v %v", entries, err)
	}
}

func TestProjectIDEControlCloseStaysOnPinnedRuntimeDirectory(t *testing.T) {
	base, private := projectIDETestDirectory(t), t.TempDir()
	control, err := newProjectIDEControl(filepath.Join(base, "control.sock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = control.Close() })
	const contents = `{"private":true}`
	if err := os.WriteFile(filepath.Join(private, "control.sock"), []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	moved := base + "-retired"
	t.Cleanup(func() { _ = os.RemoveAll(moved) })
	if err := os.Rename(base, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(private, base); err != nil {
		t.Fatal(err)
	}
	if err := control.Close(); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(filepath.Join(private, "control.sock")); err != nil || string(raw) != contents {
		t.Fatalf("private socket path removed: %s %v", raw, err)
	}
	for _, name := range []string{"control.sock", "clients"} {
		if _, err := os.Lstat(filepath.Join(moved, name)); !os.IsNotExist(err) {
			t.Fatalf("pinned runtime entry remains: %s %v", name, err)
		}
	}
}

func TestProjectIDEPreparationCannotFollowPrivateSettingsLinks(t *testing.T) {
	for _, component := range []string{"data", "data/User", "data/User/settings.json"} {
		t.Run(component, func(t *testing.T) {
			runtimeRoot, project := projectIDETestDirectory(t), t.TempDir()
			user, err := projectIDEUserBase(runtimeRoot, "workspace", project)
			if err != nil {
				t.Fatal(err)
			}
			private := t.TempDir()
			settings := filepath.Join(private, "data", "User", "settings.json")
			if err := os.MkdirAll(filepath.Dir(settings), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(settings, []byte(`{"workbench.colorTheme":"private"}`), 0o600); err != nil {
				t.Fatal(err)
			}
			before, _ := os.Stat(private)
			link := filepath.Join(user, component)
			if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(private, component), link); err != nil {
				t.Fatal(err)
			}
			host, err := NewProjectIDEHost(t.Context(), "owner", 7, runtimeRoot, t.TempDir(), func(context.Context, string, string, string) (string, error) { return project, nil }, &projectIDEFakeLauncher{}, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = host.Close() })
			_, acquireErr := host.acquire(t.Context(), project, "workspace", projectIDEKey(7, "workspace", project))
			raw, err := os.ReadFile(settings)
			after, statErr := os.Stat(private)
			if err != nil || statErr != nil || string(raw) != `{"workbench.colorTheme":"private"}` || !os.SameFile(before, after) {
				t.Fatalf("private settings changed: %s read=%v stat=%v", raw, err, statErr)
			}
			if acquireErr == nil {
				t.Fatal("settings escape accepted")
			}
		})
	}
}

func TestProjectIDEControlCannotFollowPrivateClientsLink(t *testing.T) {
	base, private := projectIDETestDirectory(t), t.TempDir()
	control, err := newProjectIDEControl(filepath.Join(base, "control.sock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = control.Close() })
	if err := os.Remove(filepath.Join(base, "clients")); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.Symlink(private, filepath.Join(base, "clients")); err != nil {
		t.Fatal(err)
	}
	before, _ := os.Stat(private)
	response := httptest.NewRecorder()
	control.serveBrowser(response, httptest.NewRequest(http.MethodPost, "/open", nil), projectIDERoute{suffix: "/open", workspaceID: "workspace", conversationID: "conversation"}, "/project", "/workspace", 7)
	entries, err := os.ReadDir(private)
	after, statErr := os.Stat(private)
	if err != nil || statErr != nil || len(entries) != 0 || !os.SameFile(before, after) {
		t.Fatalf("private clients directory changed: entries=%v read=%v stat=%v", entries, err, statErr)
	}
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("private clients link accepted: %d", response.Code)
	}
}

func TestProjectIDEControlExpiryCannotRemovePrivateHandshake(t *testing.T) {
	base, private := projectIDETestDirectory(t), t.TempDir()
	control, err := newProjectIDEControl(filepath.Join(base, "control.sock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = control.Close() })
	if err := os.Remove(filepath.Join(base, "clients")); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.Symlink(private, filepath.Join(base, "clients")); err != nil {
		t.Fatal(err)
	}
	const contents = `{"private":true}`
	if err := os.WriteFile(filepath.Join(private, "expired.json"), []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	control.clients["expired"] = &projectIDEClient{CreatedAt: time.Now().Add(-48 * time.Hour)}
	control.expireClientsLocked(time.Now())
	if raw, err := os.ReadFile(filepath.Join(private, "expired.json")); err != nil || string(raw) != contents {
		t.Fatalf("private handshake removed: %s %v", raw, err)
	}
}
