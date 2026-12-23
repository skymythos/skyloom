package agentconversation

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestThreadPublicationReceiptPersistsWithThreadAndTurnFences(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project, parent, workspace := threadFixture(t, store)
	workspace.prepare = func(_ context.Context, thread api.Thread) (api.Thread, error) {
		thread.RootPath = filepath.Join(project.RootPath, "threads", thread.Name)
		thread.Repositories[0].RemoteURL = "https://example.com:443/A/B.git"
		thread.Repositories[0].Branch = "skybot/" + thread.Name
		thread.Repositories[0].BaseBranch = "main"
		thread.Repositories[0].WorktreePath = filepath.Join(thread.RootPath, "repo-a")
		return thread, nil
	}
	thread := createThreadFixture(t, store, threadCreateRequest(project, parent, "publication-thread", "repo-a"))
	accepted := threadAcceptance(t, store, thread, "publish")
	if _, _, err := store.Accept(t.Context(), accepted, "publication"); err != nil {
		t.Fatal(err)
	}
	receipt := threadPublicationReceipt{ThreadID: thread.ID, Title: "Change", Provider: "github", Number: 7, URL: "https://example.com/a/b/pull/7", Branch: "skybot/" + thread.Name, BaseBranch: "main", Head: strings.Repeat("a", 40), Summary: "已创建 PR，尚未合并"}
	event := api.Event{Type: "thread.publication", Data: encode(receipt)}
	if err := store.AppendPlatformEvent(t.Context(), project.WorkspaceID, thread.ID, accepted.Turn.ID, event); !errors.Is(err, ErrConflict) {
		t.Fatalf("queued turn accepted publication: %v", err)
	}
	if err := store.Start(t.Context(), project.WorkspaceID, thread.ID, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.AppendPlatformEvent(t.Context(), project.WorkspaceID, thread.ID, accepted.Turn.ID, event); err != nil {
		t.Fatal(err)
	}
	detail, err := store.Detail(t.Context(), project.WorkspaceID, thread.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, persisted := range detail.Events {
		if persisted.Type != "thread.publication" {
			continue
		}
		var actual threadPublicationReceipt
		if json.Unmarshal(persisted.Data, &actual) != nil || actual != receipt || persisted.Sequence == 0 || persisted.Cursor == 0 {
			t.Fatalf("invalid persisted receipt: %+v", persisted)
		}
		found = true
	}
	if !found {
		t.Fatal("trusted publication missing from persistent conversation")
	}
	for _, field := range []string{"thread", "branch", "base", "url", "provider", "head", "title", "number", "port", "repository", "query", "credentials"} {
		invalid := receipt
		switch field {
		case "thread":
			invalid.ThreadID = "other"
		case "branch":
			invalid.Branch = "skybot/other"
		case "base":
			invalid.BaseBranch = "other"
		case "url":
			invalid.URL = "https://evil.example/a/b/pull/7"
		case "provider":
			invalid.Provider = "other"
		case "head":
			invalid.Head = "not-a-commit"
		case "title":
			invalid.Title = ""
		case "number":
			invalid.Number = 0
		case "port":
			invalid.URL = "https://example.com:8443/a/b/pull/7"
		case "repository":
			invalid.URL = "https://example.com/a/other/pull/7"
		case "query":
			invalid.URL += "?token=secret"
		case "credentials":
			invalid.URL = "https://user:secret@example.com/a/b/pull/7"
		}
		if err := store.AppendPlatformEvent(t.Context(), project.WorkspaceID, thread.ID, accepted.Turn.ID, api.Event{Type: "thread.publication", Data: encode(invalid)}); err == nil {
			t.Fatalf("invalid %s accepted", field)
		}
	}
}
