package remotetask

import (
	"testing"

	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
)

func TestStageFileListPreservesMetadataAndClassifiesLegacyRunnerFiles(t *testing.T) {
	t.Parallel()
	current := stageFileList(runnerport.StageFileList{Revision: "revision-1", Files: []runnerport.StageFile{{Path: "src/main.go", SizeBytes: 12, Digest: "abc", DigestAlgorithm: "git-object", MediaType: "text/x-go", Text: true}}}, StageFileCode)
	if current.Revision != "revision-1" || len(current.Files) != 1 || current.Files[0].MediaType != "text/x-go" || !current.Files[0].Text || current.Files[0].DigestAlgorithm != "git-object" {
		t.Fatalf("current WorkNode file projection = %#v", current)
	}

	legacy := stageFileList(runnerport.StageFileList{Files: []runnerport.StageFile{{Path: "LICENSE", SizeBytes: 1500, Digest: "def"}}}, StageFileCode)
	if len(legacy.Files) != 1 || legacy.Files[0].MediaType != "text/plain" || !legacy.Files[0].Text || legacy.Files[0].DigestAlgorithm != "git-object" {
		t.Fatalf("legacy WorkNode file projection = %#v", legacy)
	}
}
