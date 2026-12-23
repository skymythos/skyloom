package acpdriver

import (
	"strings"
	"testing"

	dagrun "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
)

func TestStagePromptIncludesOnlyCurrentAttemptHumanCorrection(t *testing.T) {
	request := dagrun.StageRequest{Stage: dagrun.Stage{ID: "read", Prompt: "Read official docs."}, ResumeDirective: &dagrun.ResumeDirective{Text: "Wait for approval before querying.", Markdown: "# Evidence\nUse the selected document."}}
	got := stagePrompt(request)
	for _, part := range []string{request.Stage.Prompt, request.ResumeDirective.Text, request.ResumeDirective.Markdown} {
		if strings.Count(got, part) != 1 {
			t.Fatal("human correction or supporting document was missing or duplicated")
		}
	}
	if strings.Index(got, request.Stage.Prompt) > strings.Index(got, request.ResumeDirective.Text) {
		t.Fatal("resumed correction must follow the original frozen task")
	}
	request.Stage.ID = "downstream"
	request.ResumeDirective = nil
	if stagePrompt(request) != request.Stage.Prompt {
		t.Fatal("another WorkNode inherited target-only correction")
	}
	request.Stage.Prompt = ""
	if strings.TrimSpace(stagePrompt(request)) == "" {
		t.Fatal("default stage prompt disappeared")
	}
}
