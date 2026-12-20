package agentconversation

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestGitLabThreadPublicationReceiptPersistsOnlyForRegisteredRepository(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project, parent, workspace := threadFixture(t, store)
	workspace.prepare = func(_ context.Context, thread api.Thread) (api.Thread, error) {
		thread.RootPath = filepath.Join(project.RootPath, "threads", thread.Name)
		thread.Repositories[0].RemoteURL = "https://git.example:443/team/Repo.git"
		thread.Repositories[0].Branch = "skybot/" + thread.Name
		thread.Repositories[0].BaseBranch = "main"
		thread.Repositories[0].WorktreePath = filepath.Join(thread.RootPath, "repo-a")
		return thread, nil
	}
	thread := createThreadFixture(t, store, threadCreateRequest(project, parent, "gitlab-publication", "repo-a"))
	accepted := threadAcceptance(t, store, thread, "publish")
	if _, _, err := store.Accept(t.Context(), accepted, "publication"); err != nil {
		t.Fatal(err)
	}
	if err := store.Start(t.Context(), project.WorkspaceID, thread.ID, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	receipt := threadPublicationReceipt{ThreadID: thread.ID, Title: "Change", Provider: "gitlab", Number: 7, URL: "https://git.example/team/Repo/-/merge_requests/7", Branch: "skybot/" + thread.Name, BaseBranch: "main", Head: strings.Repeat("a", 40), Summary: "已创建 MR，尚未合并"}
	if err := store.AppendPlatformEvent(t.Context(), project.WorkspaceID, thread.ID, accepted.Turn.ID, api.Event{Type: "thread.publication", Data: encode(receipt)}); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, url string
		number    int
	}{
		{"repository", "https://git.example/team/other/-/merge_requests/7", 7},
		{"repository case", "https://git.example/team/repo/-/merge_requests/7", 7},
		{"number", receipt.URL, 8},
		{"provider path", "https://git.example/team/Repo/pull/7", 7},
	} {
		t.Run(test.name, func(t *testing.T) {
			invalid := receipt
			invalid.URL, invalid.Number = test.url, test.number
			if err := store.AppendPlatformEvent(t.Context(), project.WorkspaceID, thread.ID, accepted.Turn.ID, api.Event{Type: "thread.publication", Data: encode(invalid)}); !errors.Is(err, ErrForbidden) {
				t.Fatalf("unregistered GitLab publication accepted: %v", err)
			}
		})
	}
	detail, err := store.Detail(t.Context(), project.WorkspaceID, thread.ID)
	if err != nil {
		t.Fatal(err)
	}
	assertSingleGitLabPublication(t, detail.Events, receipt)
}

func assertSingleGitLabPublication(t *testing.T, events []api.Event, receipt threadPublicationReceipt) {
	t.Helper()
	var publications []api.Event
	for _, event := range events {
		if event.Type == "thread.publication" {
			publications = append(publications, event)
		}
	}
	if len(publications) != 1 || string(publications[0].Data) != string(encode(receipt)) || publications[0].Cursor == 0 || publications[0].Sequence == 0 {
		t.Fatalf("expected exactly one persistent GitLab receipt: %+v", publications)
	}
}
