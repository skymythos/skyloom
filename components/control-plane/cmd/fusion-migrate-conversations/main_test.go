package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/conversationpg"
)

func TestMigrateCLIRejectsUnreplayedAndAcceptsValidVerifyOnly(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	badFile := filepath.Join(dir, "bad.json")
	badRaw, _ := json.Marshal(conversationpg.ExportBundle{
		UserID: "u-1", WorkspaceID: "ws-1", JournalReplayed: false, PendingJournalEntries: 1,
	})
	if err := os.WriteFile(badFile, badRaw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := runMigration(t.Context(), migrateOptions{exportFile: badFile, verifyOnly: true}); err == nil {
		t.Fatal("expected verify-only failure for un-replayed journal")
	}

	goodFile := filepath.Join(dir, "good.json")
	goodRaw, _ := json.Marshal(conversationpg.ExportBundle{
		UserID: "u-1", WorkspaceID: "ws-1", JournalReplayed: true, RecoverCompleted: true,
		Conversations: []conversationpg.Conversation{{ID: "c-1", Document: json.RawMessage(`{}`)}},
	})
	if err := os.WriteFile(goodFile, goodRaw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := runMigration(t.Context(), migrateOptions{exportFile: goodFile, verifyOnly: true}); err != nil {
		t.Fatalf("expected verify-only success, got %v", err)
	}
}
