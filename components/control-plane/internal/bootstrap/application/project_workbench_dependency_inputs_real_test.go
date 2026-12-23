package application

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// 依赖准入不自动传送代码；验收必须证明模型实际准备了正确版本的输入。
func assertProjectDDependencyInputs(t *testing.T, w *dispatchRunnerWire, e *projectRealEvidence) {
	t.Helper()
	var threadID string
	for _, item := range e.Workbench.Snapshot.WorkItems {
		if len(item.Dependencies) == 2 {
			threadID = item.ThreadID
		}
	}
	for _, thread := range e.Workbench.Snapshot.Threads {
		if thread.ID != threadID {
			continue
		}
		if len(thread.Repositories) == 0 {
			t.Fatal("dependency workspace has no repository inputs")
		}
		for _, repo := range thread.Repositories {
			parent := filepath.Join(w.project.RootPath, "repositories", repo.Path)
			for _, name := range []string{"slug.go", "totals.go", "contract_test.go", "go.mod"} {
				expected, err := os.ReadFile(filepath.Join(parent, name))
				if err != nil {
					t.Fatal(err)
				}
				actual, err := os.ReadFile(filepath.Join(repo.WorktreePath, name))
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(expected, actual) {
					t.Fatalf("dependency input %s differs from accepted integration", name)
				}
			}
			command := exec.CommandContext(t.Context(), "go", "test", "-count=1", "./...")
			command.Dir = repo.WorktreePath
			output, err := command.CombinedOutput()
			if err != nil {
				t.Fatalf("dependency workspace tests failed: %v %s", err, output)
			}
			doc, err := os.ReadFile(filepath.Join(repo.WorktreePath, "INTEGRATION.md"))
			if err != nil || !strings.Contains(string(doc), "hello-team=7") {
				t.Fatalf("unproven integration document: %v", err)
			}
		}
		return
	}
	t.Fatal("dependency Thread inputs unavailable")
}
