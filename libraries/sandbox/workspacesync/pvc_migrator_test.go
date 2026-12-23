package workspacesync_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/workspacesync"
)

func TestMigrateDirectoryToS3ExcludesSecretsAndSymlinksAndVerifiesDigests(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	mustWrite := func(rel, content string) {
		t.Helper()
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite("repositories/demo/main.go", "package main\n")
	mustWrite("inputs/prompt.txt", "hello input")
	mustWrite("artifacts/build.log", "build ok")
	mustWrite(".ssh/id_rsa", "PRIVATE-KEY-MUST-EXCLUDE")
	mustWrite(".fusion/skybot-subscriptions/token.json", "OAUTH-MUST-EXCLUDE")
	if err := os.Symlink("/etc/hosts", filepath.Join(root, "escape-link")); err != nil {
		t.Fatal(err)
	}

	engine := workspacesync.NewSyncEngine(transcriptstore.NewMemoryBlobSink())
	scope := workspacesync.TenantScope{OrgID: "org-1", WorkspaceID: "ws-1", UserID: "alice"}
	report, err := engine.MigrateDirectoryToS3(t.Context(), scope, root, 1)
	if err != nil {
		t.Fatalf("MigrateDirectoryToS3: %v", err)
	}
	if report.UploadedFiles != 3 || report.VerifiedFiles != 3 || report.ExcludedFiles != 2 || report.SkippedLinks != 1 {
		t.Fatalf("unexpected PVCMigrationReport: %+v", report)
	}
}
