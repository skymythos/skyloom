package knowledgesync

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync/githubwiki"
)

type lookupWiki struct{ snapshot githubwiki.Snapshot }

func (w *lookupWiki) Prepare(_ context.Context, request githubwiki.Request) (githubwiki.Request, error) {
	return request, nil
}
func (w *lookupWiki) Read(context.Context, githubwiki.Request) (githubwiki.Snapshot, error) {
	return w.snapshot, nil
}
func (w *lookupWiki) Authorize(context.Context, githubwiki.Request) error { return nil }

func lookupFixture(n int) (*lookupWiki, documentsync.SourceRoot) {
	docs := make([]githubwiki.Document, n)
	for i := range docs {
		docs[i] = githubwiki.Document{Path: fmt.Sprintf("dir/%04d.md", i), MediaType: "text/markdown", Content: []byte("wiki body")}
	}
	return &lookupWiki{snapshot: githubwiki.Snapshot{Commit: "commit", Documents: docs}}, documentsync.SourceRoot{Task: &documentsync.TaskConfig{SourceType: "github_wiki", Selection: documentsync.Selection{Include: []string{"wiki:*"}}}}
}

func BenchmarkWikiFetchSnapshot(b *testing.B) {
	for _, count := range []int{1, 50, 5000} {
		b.Run(fmt.Sprintf("documents=5000/fetch=%d", count), func(b *testing.B) {
			wiki, root := lookupFixture(5000)
			ctx := context.Background()
			requests := make([]documentsync.FetchRequest, count)
			for i := range requests {
				requests[i].Document.ExternalID = wiki.snapshot.Documents[(i*4999)/max(count-1, 1)].Path
			}
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				b.StopTimer()
				provider := &knowledgeSyncRunProvider{service: &SyncService{wiki: wiki}, root: root}
				if _, err := provider.ListDocuments(ctx, documentsync.ListRequest{}); err != nil {
					b.Fatal(err)
				}
				b.StartTimer()
				for _, req := range requests {
					if _, err := provider.FetchDocument(ctx, req); err != nil {
						b.Fatal(err)
					}
				}
			}
		})
	}
}

func TestWikiFetchSnapshotPreservesLookupAndSelection(t *testing.T) {
	wiki := &lookupWiki{snapshot: githubwiki.Snapshot{Commit: "first", Documents: []githubwiki.Document{
		{Path: "one/Page.md", Title: "Page", MediaType: "text/markdown", Content: []byte("first")},
		{Path: "two/Page.md", Title: "Page", MediaType: "text/plain", Content: []byte("second")},
		{Path: "one/Page.md", Title: "duplicate", MediaType: "text/plain", Content: []byte("later")},
	}}}
	root := documentsync.SourceRoot{Task: &documentsync.TaskConfig{SourceType: "github_wiki", Selection: documentsync.Selection{Include: []string{"one/"}}}}
	provider := &knowledgeSyncRunProvider{service: &SyncService{wiki: wiki}, root: root}
	page, err := provider.ListDocuments(t.Context(), documentsync.ListRequest{})
	if err != nil || !page.Complete || page.Checkpoint != "first" || len(page.Documents) != 2 {
		t.Fatalf("page=%+v err=%v", page, err)
	}
	first, err := provider.FetchDocument(t.Context(), documentsync.FetchRequest{Document: documentsync.ProviderDocument{ExternalID: "one/Page.md"}})
	if err != nil || string(first.Body) != "first" || provider.wikiSnapshot.Load().index.Load() != nil {
		t.Fatalf("single fetch should use the snapshot directly: %+v %v", first, err)
	}
	for range 20 {
		for _, tc := range []struct {
			path, body, media string
			found             bool
		}{
			{"one/Page.md", "first", "text/markdown", true},
			{"two/Page.md", "second", "text/plain", true},
			{"missing", "", "", false},
		} {
			content, err := provider.FetchDocument(t.Context(), documentsync.FetchRequest{Document: documentsync.ProviderDocument{ExternalID: tc.path}})
			if tc.found && (err != nil || string(content.Body) != tc.body || content.MediaType != tc.media) || !tc.found && !errors.Is(err, documentsync.ErrNotFound) {
				t.Fatalf("lookup %q: content=%+v err=%v", tc.path, content, err)
			}
		}
	}
	if provider.wikiSnapshot.Load().index.Load() == nil {
		t.Fatal("batch did not build the snapshot index")
	}
	if wiki.snapshot.Documents[2].Path != "one/Page.md" || string(wiki.snapshot.Documents[2].Content) != "later" {
		t.Fatal("source snapshot changed")
	}
	wiki.snapshot = githubwiki.Snapshot{Commit: "second", Documents: []githubwiki.Document{{Path: "one/Page.md", MediaType: "text/plain", Content: []byte("new")}}}
	if _, err = provider.ListDocuments(t.Context(), documentsync.ListRequest{}); err != nil {
		t.Fatal(err)
	}
	content, err := provider.FetchDocument(t.Context(), documentsync.FetchRequest{Document: documentsync.ProviderDocument{ExternalID: "one/Page.md"}})
	if err != nil || string(content.Body) != "new" || content.MediaType != "text/plain" {
		t.Fatalf("new snapshot: %+v %v", content, err)
	}
	if _, err = provider.FetchDocument(t.Context(), documentsync.FetchRequest{Document: documentsync.ProviderDocument{ExternalID: "two/Page.md"}}); !errors.Is(err, documentsync.ErrNotFound) {
		t.Fatalf("stale index: %v", err)
	}
}

func TestWikiFetchSnapshotConcurrent(t *testing.T) {
	wiki, root := lookupFixture(5000)
	first := &knowledgeSyncRunProvider{service: &SyncService{wiki: wiki}, root: root}
	second := &knowledgeSyncRunProvider{service: &SyncService{wiki: wiki}, root: root}
	for _, provider := range []*knowledgeSyncRunProvider{first, second} {
		if _, err := provider.ListDocuments(t.Context(), documentsync.ListRequest{}); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	failures := make(chan error, 32)
	for i := range 32 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			provider := first
			if i%2 == 0 {
				provider = second
			}
			for j := range 50 {
				doc := wiki.snapshot.Documents[(i*50+j)%len(wiki.snapshot.Documents)]
				content, err := provider.FetchDocument(context.Background(), documentsync.FetchRequest{Document: documentsync.ProviderDocument{ExternalID: doc.Path}})
				if err != nil {
					failures <- fmt.Errorf("%s: %w", doc.Path, err)
					return
				}
				if string(content.Body) != string(doc.Content) || content.MediaType != doc.MediaType {
					failures <- fmt.Errorf("%s: unexpected content", doc.Path)
					return
				}
			}
		}(i)
	}
	wg.Wait()
	if first.wikiSnapshot.Load().index.Load() == nil || second.wikiSnapshot.Load().index.Load() == nil || first.wikiSnapshot.Load().index.Load() == second.wikiSnapshot.Load().index.Load() {
		t.Fatal("runs did not build independent snapshot indexes")
	}
	close(failures)
	for err := range failures {
		t.Error(err)
	}
}
