package runnerv1

import "testing"

func TestStageFileClassificationIsStableForSourceAndExtensionlessText(t *testing.T) {
	t.Parallel()
	for path, want := range map[string]string{
		"LICENSE": "text/plain", "README.md": "text/markdown", "main.go": "text/x-go", "workflow.yml": "application/yaml",
	} {
		if got := StageFileMediaType(path); got != want {
			t.Errorf("StageFileMediaType(%q) = %q, want %q", path, got, want)
		}
	}
	if !StageFileLikelyText([]byte("Copyright 2026\n"), "LICENSE") {
		t.Fatal("LICENSE was not classified as text")
	}
	if StageFileLikelyText([]byte{'P', 'N', 'G', 0, 1}, "asset.bin") {
		t.Fatal("NUL-bearing payload was classified as text")
	}
}
