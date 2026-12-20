package sandboxprovider

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	dagrun "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
)

func TestGitWorktreeRunnerPreservesSerialCodePromotionAcrossRetry(t *testing.T) {
	repository := filepath.Join(t.TempDir(), "repository")
	runGit(t, "", "init", "-b", "main", repository)
	if err := os.WriteFile(filepath.Join(repository, "README.md"), []byte("# fixture\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, repository, "add", "README.md")
	runGit(t, repository, "-c", "user.name=Fusion Test", "-c", "user.email=fusion@example.invalid", "commit", "-m", "initial")

	provider := NewGitWorktree(GitWorktreeConfig{BaseDir: filepath.Join(t.TempDir(), "sandboxes"), Repository: repository})
	sandbox, err := provider.Prepare(t.Context(), Request{TaskID: "task-dag", BaseBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	executor := &serialCodeExecutor{}
	flow := dagrun.Flow{WorkNodes: []dagrun.Stage{
		{ID: "implement", Title: "Implement", Outputs: []string{"implement.md"}, PromoteChanges: true},
		{ID: "verify", Title: "Verify", DependsOn: []string{"implement"}, Inputs: []string{"implement.md"}, Outputs: []string{"verify.md"}},
		{ID: "fix", Title: "Fix", DependsOn: []string{"implement", "verify"}, Inputs: []string{"implement.md", "verify.md"}, Outputs: []string{"fix.md"}, PromoteChanges: true, MaxAttempts: 2},
	}}
	runner := dagrun.NewRunner(executor)
	snapshot, err := runner.Run(t.Context(), dagrun.RunRequest{
		TaskID: "task-dag", RootDir: sandbox.RootDir, Flow: flow,
		PrepareWorkDir: func(ctx context.Context, request dagrun.StageRequest) (string, error) {
			return provider.PrepareAttempt(ctx, sandbox, AttemptRequest{WorkNodeID: request.Stage.ID, AttemptID: fmt.Sprintf("attempt-%d", request.Attempt)})
		},
		FreezeWorkDir: func(ctx context.Context, request dagrun.StageRequest) (string, error) {
			return provider.SnapshotAttempt(ctx, sandbox, AttemptRequest{WorkNodeID: request.Stage.ID, AttemptID: fmt.Sprintf("attempt-%d", request.Attempt)}, request.WorkDir)
		},
		CompleteWorkDir: func(ctx context.Context, request dagrun.StageRequest) error {
			return provider.PromoteAttempt(ctx, sandbox, AttemptRequest{WorkNodeID: request.Stage.ID, AttemptID: fmt.Sprintf("attempt-%d", request.Attempt)}, request.WorkDir)
		},
	})
	if err != nil {
		t.Fatalf("run DAG: %v", err)
	}
	if snapshot.Status != dagrun.TaskCompleted {
		t.Fatalf("task status = %s", snapshot.Status)
	}
	if executor.fixCalls != 2 {
		t.Fatalf("fix attempts = %d, want 2", executor.fixCalls)
	}
	if got := strings.TrimSpace(runGit(t, repository, "show", "fusion/task-dag:IMPLEMENT.txt")); got != "implemented" {
		t.Fatalf("final implementation = %q", got)
	}
	if got := strings.TrimSpace(runGit(t, repository, "show", "fusion/task-dag:FIX.txt")); got != "fixed" {
		t.Fatalf("final fix = %q", got)
	}
	if _, err := runGitOutput(repository, "show", "fusion/task-dag:VERIFY.tmp"); err == nil {
		t.Fatal("non-promoting verification change reached task branch")
	}
}

type serialCodeExecutor struct {
	mu       sync.Mutex
	fixCalls int
}

func (executor *serialCodeExecutor) Execute(_ context.Context, request dagrun.StageRequest) error {
	switch request.Stage.ID {
	case "implement":
		if err := os.WriteFile(filepath.Join(request.WorkDir, "IMPLEMENT.txt"), []byte("implemented\n"), 0o644); err != nil {
			return err
		}
	case "verify":
		if content, err := os.ReadFile(filepath.Join(request.WorkDir, "IMPLEMENT.txt")); err != nil || string(content) != "implemented\n" {
			return fmt.Errorf("verification did not receive promoted implementation: %q, %w", content, err)
		}
		if err := os.WriteFile(filepath.Join(request.WorkDir, "VERIFY.tmp"), []byte("verification scratch\n"), 0o644); err != nil {
			return err
		}
	case "fix":
		if content, err := os.ReadFile(filepath.Join(request.WorkDir, "IMPLEMENT.txt")); err != nil || string(content) != "implemented\n" {
			return fmt.Errorf("fix did not receive promoted implementation: %q, %w", content, err)
		}
		if _, err := os.Stat(filepath.Join(request.WorkDir, "VERIFY.tmp")); !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("fix inherited non-promoted verification change: %w", err)
		}
		executor.mu.Lock()
		executor.fixCalls++
		call := executor.fixCalls
		executor.mu.Unlock()
		if call == 1 {
			return errors.New("simulated fix failure")
		}
		if err := os.WriteFile(filepath.Join(request.WorkDir, "FIX.txt"), []byte("fixed\n"), 0o644); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unexpected WorkNode %q", request.Stage.ID)
	}
	return writeDAGTestArtifacts(request)
}

func writeDAGTestArtifacts(request dagrun.StageRequest) error {
	entries := make([]string, 0, len(request.Stage.Outputs))
	files := make([]string, 0, len(request.Stage.Outputs))
	for _, output := range request.Stage.Outputs {
		if err := os.WriteFile(filepath.Join(request.OutputDir, output), []byte(request.Stage.ID+" output\n"), 0o644); err != nil {
			return err
		}
		entries = append(entries, `{"name":"`+output+`","path":"`+output+`"}`)
		files = append(files, "- `"+output+"` — test artifact")
	}
	if err := os.WriteFile(filepath.Join(request.AttemptDir, "artifacts.json"), []byte(`{"artifacts":[`+strings.Join(entries, ",")+`]}`+"\n"), 0o644); err != nil {
		return err
	}
	result := "# Stage Summary\n\n## 结果 / Outcome\n\nCompleted.\n\n## 文件 / Files\n\n" + strings.Join(files, "\n") + "\n\n## 链接 / Links\n\n- 无 / None\n\n## 验证 / Verification\n\n- Checks passed.\n\n## 风险与后续 / Risks and follow-ups\n\n- 无 / None\n"
	return os.WriteFile(filepath.Join(request.AttemptDir, "result.md"), []byte(result), 0o644)
}
