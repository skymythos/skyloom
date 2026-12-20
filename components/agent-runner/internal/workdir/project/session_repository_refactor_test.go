package project

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestRepositoryRawChangesRejectMalformedRecordsAndPaths(t *testing.T) {
	t.Parallel()
	for name, output := range map[string]string{
		"missing path":       ":100644 100644 a b M",
		"missing header":     "file\x00name\x00",
		"missing metadata":   ":100644 M\x00name\x00",
		"missing rename":     ":100644 100644 a b R100\x00before",
		"escaping path":      ":100644 100644 a b M\x00../outside\x00",
		"escaping old path":  ":100644 100644 a b R100\x00../outside\x00after\x00",
		"escaping copy path": ":100644 100644 a b C100\x00before\x00/absolute\x00",
	} {
		t.Run(name, func(t *testing.T) {
			files, truncated, err := parseRepositoryRawChanges([]byte(output))
			if err == nil || files != nil || truncated {
				t.Fatalf("malformed records accepted: %+v %v %v", files, truncated, err)
			}
		})
	}
	files, truncated, err := parseRepositoryRawChanges([]byte(":100644 100644 a b C100\x00before name\x00after\nname\x00"))
	if err != nil || truncated || len(files) != 1 || files[0] != (sessionRepositoryFile{Path: "after\nname", OldPath: "before name", Status: "renamed"}) {
		t.Fatalf("copy/quoted path=%+v truncated=%v err=%v", files, truncated, err)
	}
}

func TestRepositoryRawChangesStopAtExistingLimitBeforeReadingTail(t *testing.T) {
	t.Parallel()
	var output strings.Builder
	for index := range maxRepositoryChanges {
		fmt.Fprintf(&output, ":100644 100644 a b M\x00file-%04d\x00", index)
	}
	output.WriteString("malformed tail beyond limit")
	files, truncated, err := parseRepositoryRawChanges([]byte(output.String()))
	if err != nil || !truncated || len(files) != maxRepositoryChanges || files[len(files)-1].Path != "file-1999" {
		t.Fatalf("limit changed: len=%d truncated=%v err=%v", len(files), truncated, err)
	}
}

func TestRepositoryConflictsRejectInvalidPathsAndReplaceRename(t *testing.T) {
	t.Parallel()
	for _, output := range []string{"no-tab\x00", "100644 hash 1\t../outside\x00"} {
		if _, err := parseRepositoryConflicts([]byte(output)); err == nil {
			t.Fatal("malformed conflict admitted")
		}
	}
	conflicts, err := parseRepositoryConflicts([]byte("100644 hash 1\tafter name\x00100644 hash 2\tafter name\x00"))
	if err != nil || len(conflicts) != 1 {
		t.Fatalf("conflicts=%v err=%v", conflicts, err)
	}
	files := []sessionRepositoryFile{{Path: "after name", OldPath: "before", Status: "renamed"}}
	for name := range conflicts {
		files = markRepositoryConflict(files, name)
	}
	if len(files) != 1 || files[0] != (sessionRepositoryFile{Path: "after name", Status: "conflicted"}) {
		t.Fatalf("conflict kept obsolete rename: %+v", files)
	}
	files = markRepositoryConflict(files, "only-index")
	if len(files) != 2 || files[1].Status != "conflicted" {
		t.Fatalf("index-only conflict lost: %+v", files)
	}
}

func TestRepositoryInspectionAndReviewRemainAvailableWithoutWriterAdmission(t *testing.T) {
	t.Parallel()
	boundary, repository := repositoryFixture(t, "repo")
	writeRepoFile(t, repository, "file.txt", "base\n")
	runGit(t, repository, "add", ".")
	runGit(t, repository, "commit", "-m", "base")
	if _, valid := inspectRepository(t.Context(), boundary, "repo", repository); !valid {
		t.Fatal("inspection required Git writer admission")
	}
	if _, _, err := readRepositoryChanges(t.Context(), repository, "HEAD"); err != nil {
		t.Fatal("changes required Git writer admission", err)
	}
	root, err := os.OpenRoot(repository)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	if _, err = readRepositoryDiff(t.Context(), root, "HEAD", sessionRepositoryFile{Path: "file.txt", Status: "modified"}); err != nil {
		t.Fatal("diff required Git writer admission", err)
	}
}

func TestRepositoryDiffKeepsResolvedHeadWhileReadingLatestWorkingTree(t *testing.T) {
	t.Parallel()
	_, repository := repositoryFixture(t, "repo")
	writeRepoFile(t, repository, "file.txt", "original\n")
	runGit(t, repository, "add", ".")
	runGit(t, repository, "commit", "-m", "base")
	command := exec.Command("git", "rev-parse", "HEAD")
	command.Dir = repository
	head, err := command.Output()
	if err != nil {
		t.Fatal(err)
	}
	writeRepoFile(t, repository, "file.txt", "new head\n")
	runGit(t, repository, "commit", "-am", "advance")
	writeRepoFile(t, repository, "file.txt", "staged\n")
	runGit(t, repository, "add", "file.txt")
	writeRepoFile(t, repository, "file.txt", "working\n")
	root, err := os.OpenRoot(repository)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	files, truncated, err := readRepositoryChanges(t.Context(), repository, strings.TrimSpace(string(head)))
	if err != nil || truncated || len(files) != 1 {
		t.Fatalf("changes=%+v truncated=%v err=%v", files, truncated, err)
	}
	result, err := readRepositoryDiff(t.Context(), root, strings.TrimSpace(string(head)), files[0])
	if err != nil || result.Original != "original\n" || result.Modified != "working\n" {
		t.Fatalf("resolved HEAD or working content changed: %+v err=%v", result, err)
	}
}
