package project

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProjectIDEUserStateSurvivesRuntimeGenerations(t *testing.T) {
	runtimeRoot, projectRoot, seed := projectIDETestDirectory(t), t.TempDir(), t.TempDir()
	first := openProjectIDEGeneration(t, runtimeRoot, projectRoot, seed, 7)
	if !strings.HasPrefix(filepath.Base(filepath.Dir(first.UserDataDir)), "p-") {
		t.Fatalf("new user state is generation scoped: %s", first.UserDataDir)
	}
	settingsPath := filepath.Join(first.UserDataDir, "User", "settings.json")
	if err := os.WriteFile(settingsPath, []byte(`{"chat.disableAIFeatures":false,"workbench.colorTheme":"User Theme","editor.fontSize":17}`), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(first.ExtensionsDir, "user-extension"), []byte("installed"), 0o640); err != nil {
		t.Fatal(err)
	}
	second := openProjectIDEGeneration(t, runtimeRoot, projectRoot, seed, 8)
	if second.UserDataDir != first.UserDataDir || second.ExtensionsDir != first.ExtensionsDir {
		t.Fatalf("user state changed across generations: %#v %#v", first, second)
	}
	if second.SocketPath == first.SocketPath || second.WorkspaceFile == first.WorkspaceFile {
		t.Fatalf("runtime control state was reused: %#v %#v", first, second)
	}
	assertProjectIDEUserState(t, second)
}

func TestProjectIDELegacyUserStateSurvivesFurtherGenerations(t *testing.T) {
	runtimeRoot, projectRoot, seed := projectIDETestDirectory(t), t.TempDir(), t.TempDir()
	oldBase := filepath.Join(runtimeRoot, projectIDEKey(3, "workspace", projectRoot))
	for _, directory := range []string{filepath.Join(oldBase, "data", "User"), filepath.Join(oldBase, "extensions")} {
		if err := os.MkdirAll(directory, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(oldBase, "data", "User", "settings.json"), []byte(`{"workbench.colorTheme":"User Theme","editor.fontSize":17}`), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(oldBase, "extensions", "user-extension"), []byte("installed"), 0o640); err != nil {
		t.Fatal(err)
	}
	// 同一代的另一项目目录不能仅凭目录名相似就继承用户状态。
	other := filepath.Join(runtimeRoot, projectIDEKey(9, "other-workspace", projectRoot))
	if err := os.MkdirAll(filepath.Join(other, "data"), 0o750); err != nil {
		t.Fatal(err)
	}
	for _, generation := range []uint64{10, 11} {
		config := openProjectIDEGeneration(t, runtimeRoot, projectRoot, seed, generation)
		if config.UserDataDir != filepath.Join(oldBase, "data") || config.ExtensionsDir != filepath.Join(oldBase, "extensions") {
			t.Fatalf("generation %d did not reuse legacy state: %#v", generation, config)
		}
		if strings.HasPrefix(config.SocketPath, oldBase) || strings.HasPrefix(config.WorkspaceFile, oldBase) {
			t.Fatalf("generation %d reused legacy control state: %#v", generation, config)
		}
		assertProjectIDEUserState(t, config)
	}
	if _, err := os.Stat(filepath.Join(oldBase, "extensions", "user-extension")); err != nil {
		t.Fatalf("legacy directory was changed: %v", err)
	}
}

func TestProjectIDEUserStateSelectsNewestCompleteLegacyDirectory(t *testing.T) {
	runtimeRoot, projectRoot := t.TempDir(), t.TempDir()
	for _, candidate := range []struct {
		generation uint64
		complete   bool
	}{
		{generation: 2, complete: true},
		{generation: 4, complete: true},
		{generation: 5, complete: false},
	} {
		base := filepath.Join(runtimeRoot, projectIDEKey(candidate.generation, "workspace", projectRoot))
		if err := os.MkdirAll(filepath.Join(base, "data"), 0o750); err != nil {
			t.Fatal(err)
		}
		if candidate.complete {
			if err := os.MkdirAll(filepath.Join(base, "extensions"), 0o750); err != nil {
				t.Fatal(err)
			}
		}
	}
	selected, err := projectIDEUserBase(runtimeRoot, "workspace", projectRoot)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(runtimeRoot, projectIDEKey(4, "workspace", projectRoot))
	if selected != want {
		t.Fatalf("selected %q, want newest complete %q", selected, want)
	}
}

func openProjectIDEGeneration(t *testing.T, runtimeRoot, projectRoot, seed string, generation uint64) LaunchConfig {
	t.Helper()
	launcher := &projectIDEFakeLauncher{}
	host, err := NewProjectIDEHost(t.Context(), "owner", generation, runtimeRoot, seed, func(context.Context, string, string, string) (string, error) {
		return projectRoot, nil
	}, launcher, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := host.acquire(t.Context(), projectRoot, "workspace", projectIDEKey(generation, "workspace", projectRoot)); err != nil {
		t.Fatalf("open generation %d: %v", generation, err)
	}
	if len(launcher.configs) != 1 {
		t.Fatalf("open generation %d: launches=%d", generation, len(launcher.configs))
	}
	if err := host.Close(); err != nil {
		t.Fatal(err)
	}
	return launcher.configs[0]
}

func assertProjectIDEUserState(t *testing.T, config LaunchConfig) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(config.UserDataDir, "User", "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	var settings map[string]any
	if err := json.Unmarshal(raw, &settings); err != nil {
		t.Fatal(err)
	}
	if settings["workbench.colorTheme"] != "User Theme" || settings["editor.fontSize"] != float64(17) || settings["chat.disableAIFeatures"] != true {
		t.Fatalf("user settings or required platform policy lost: %s", raw)
	}
	if raw, err := os.ReadFile(filepath.Join(config.ExtensionsDir, "user-extension")); err != nil || string(raw) != "installed" {
		t.Fatalf("user extension lost: %s %v", raw, err)
	}
}
