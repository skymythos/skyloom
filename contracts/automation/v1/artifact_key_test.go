package automation

import (
	"strings"
	"testing"
)

func TestWorkspaceSegment(t *testing.T) {
	for _, id := range []string{"engineering", "ws-1", "A_b-9", strings.Repeat("a", 64)} {
		if got, err := WorkspaceSegment(id); err != nil || got != id {
			t.Fatalf("%q: got %q %v", id, got, err)
		}
	}
	encoded := map[string]bool{}
	for _, id := range []string{"team.alpha", "../escape", "a/b", "中文", "-lead", strings.Repeat("a", 65), "h.0123"} {
		got, err := WorkspaceSegment(id)
		if err != nil || !strings.HasPrefix(got, "h.") || len(got) != 34 || strings.ContainsAny(got, `/\`) {
			t.Fatalf("%q: got %q %v", id, got, err)
		}
		if again, _ := WorkspaceSegment(id); again != got {
			t.Fatalf("%q: encoding is not deterministic", id)
		}
		if encoded[got] {
			t.Fatalf("%q: segment collision", id)
		}
		encoded[got] = true
	}
	for _, id := range []string{"", " lead", "trail ", "tab\tin", strings.Repeat("a", 129), "nul\x00"} {
		if _, err := WorkspaceSegment(id); err == nil || ValidWorkspaceID(id) {
			t.Fatalf("%q must be rejected", id)
		}
	}
}

func TestArtifactKeys(t *testing.T) {
	run := "automation-" + strings.Repeat("b", 32)
	key, err := ArtifactKey("engineering", run, "probe", 2)
	if err != nil || key != "automation/engineering/runs/"+run+"/probe/a2" {
		t.Fatalf("got %q %v", key, err)
	}
	prefix, err := ArtifactRunPrefix("engineering", run)
	if err != nil || !strings.HasPrefix(key, prefix) {
		t.Fatalf("prefix %q %v", prefix, err)
	}
	for name, call := range map[string]func() error{
		"workspace": func() error { _, err := ArtifactKey("", run, "probe", 1); return err },
		"run":       func() error { _, err := ArtifactKey("engineering", "bad", "probe", 1); return err },
		"node":      func() error { _, err := ArtifactKey("engineering", run, "a/b", 1); return err },
		"empty":     func() error { _, err := ArtifactKey("engineering", run, "", 1); return err },
		"attempt":   func() error { _, err := ArtifactKey("engineering", run, "probe", 0); return err },
	} {
		if call() == nil {
			t.Fatalf("%s: invalid artifact key accepted", name)
		}
	}
}

func TestOwnsArtifactKey(t *testing.T) {
	run := "automation-" + strings.Repeat("c", 32)
	other := "automation-" + strings.Repeat("d", 32)
	cases := map[string]bool{
		"automation/engineering/runs/" + run + "/probe/a1/out.txt":   true,
		"engineering/runs/" + run + "/probe/a1/out.txt":              false,
		"automation/engineering/runs/" + other + "/probe/a1/out.txt": false,
		"automation/finance/runs/" + run + "/probe/a1/out.txt":       false,
		"finance/runs/" + run + "/probe/a1/out.txt":                  false,
		"knowledge/engineering/doc.pdf":                              false,
	}
	for key, want := range cases {
		if got := OwnsArtifactKey("engineering", run, key); got != want {
			t.Fatalf("%q: got %v want %v", key, got, want)
		}
	}
	if OwnsArtifactKey("", run, "/runs/"+run+"/x") || OwnsArtifactKey("engineering", "bad", "engineering/runs/bad/x") {
		t.Fatal("invalid workspace or run must own nothing")
	}
}

func TestExecuteRequestWorkspaceID(t *testing.T) {
	request := ExecuteRequest{Revision: Revision{Definition: Definition{WorkspaceID: "finance"}}}
	if request.WorkspaceID() != "finance" {
		t.Fatalf("got %q", request.WorkspaceID())
	}
}
