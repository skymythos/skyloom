package projectide

import (
	"errors"
	"sync"
	"testing"
	"time"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

func TestEmbeddedRegistryLifecycle(t *testing.T) {
	r := NewRegistry()
	defer r.Close()
	sc := Scope{"w1", "c1"}
	base := "/__fusion_preview/workspaces/w1/conversations/c1/ports/5173/"
	calls := 0
	register := func() error { calls++; return nil }
	first, err := r.IssueEmbedded("u1", sc, 7, 5173, base, runnerv1.ProjectPreviewPreserveBase, register)
	if err != nil {
		t.Fatal(err)
	}
	same, err := r.IssueEmbedded("u1", sc, 7, 5173, base, runnerv1.ProjectPreviewPreserveBase, register)
	if err != nil || same.ID != first.ID || calls != 1 {
		t.Fatalf("reuse %v %v calls=%d", same, err, calls)
	}
	old, _ := r.LookupEmbedded("u1", sc, 5173, 7)
	if _, err := r.IssueEmbedded("u1", Scope{"w1", "c2"}, 7, 5173, "/other/", runnerv1.ProjectPreviewPreserveBase, register); !errors.Is(err, ErrBaseConflict) {
		t.Fatalf("conflict %v", err)
	}
	if calls != 1 {
		t.Fatal("conflict touched runner")
	}
	next, err := r.IssueEmbedded("u1", sc, 7, 5173, base, runnerv1.ProjectPreviewStripBase, register)
	if err != nil || next.ID == first.ID || next.URL != first.URL {
		t.Fatalf("replace %v %v", next, err)
	}
	select {
	case <-old.Context.Done():
	default:
		t.Fatal("old grant not canceled")
	}
	if _, err := r.LookupEmbedded("u2", sc, 5173, 7); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := r.LookupEmbedded("u1", sc, 5173, 8); !errors.Is(err, ErrGeneration) {
		t.Fatal(err)
	}
	if r.Revoke("u1", sc, first.ID) {
		t.Fatal("old id revoked replacement")
	}
	if !r.Revoke("u1", sc, next.ID) {
		t.Fatal("revoke failed")
	}
	if _, err := r.LookupEmbedded("u1", sc, 5173, 7); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	third, err := r.IssueEmbedded("u1", sc, 8, 5173, base, runnerv1.ProjectPreviewPreserveBase, register)
	if err != nil {
		t.Fatal(err)
	}
	r.now = func() time.Time { return third.ExpiresAt.Add(time.Second) }
	r.List("u1", sc, 8)
	if _, err := r.LookupEmbedded("u1", sc, 5173, 8); !errors.Is(err, ErrExpired) {
		t.Fatal(err)
	}
}
func TestEmbeddedConcurrentRegistrationAndFailure(t *testing.T) {
	r := NewRegistry()
	defer r.Close()
	sc := Scope{"w1", "c1"}
	calls := 0
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if _, err := r.IssueEmbedded("u1", sc, 7, 5173, "/base/", runnerv1.ProjectPreviewPreserveBase, func() error { calls++; return nil }); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if calls != 1 || len(r.List("u1", sc, 7)) != 1 {
		t.Fatalf("calls=%d", calls)
	}
	if _, err := r.IssueEmbedded("u1", sc, 7, 5174, "/new/", runnerv1.ProjectPreviewStripBase, func() error { return errors.New("offline") }); err == nil {
		t.Fatal("registration failure hidden")
	}
	if _, err := r.LookupEmbedded("u1", sc, 5174, 7); !errors.Is(err, ErrNotFound) {
		t.Fatal("failed registration issued grant")
	}
}

func TestSlowRegistrationDoesNotBlockRevokeOrResurrectGrant(t *testing.T) {
	r := NewRegistry()
	defer r.Close()
	sc := Scope{"w1", "c1"}
	first, err := r.IssueEmbedded("u1", sc, 7, 5173, "/base/", runnerv1.ProjectPreviewPreserveBase, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	started, release := make(chan struct{}), make(chan struct{})
	result := make(chan error, 1)
	go func() {
		_, err := r.IssueEmbedded("u1", sc, 7, 5173, "/base/", runnerv1.ProjectPreviewStripBase, func() error { close(started); <-release; return nil })
		result <- err
	}()
	<-started
	revoked := make(chan bool, 1)
	go func() { revoked <- r.Revoke("u1", sc, first.ID) }()
	select {
	case ok := <-revoked:
		if !ok {
			t.Error("revoke failed")
		}
	case <-time.After(time.Second):
		close(release)
		t.Fatal("revoke blocked by Runner I/O")
	}
	close(release)
	if err := <-result; !errors.Is(err, ErrRevoked) {
		t.Fatalf("got %v", err)
	}
	if _, err := r.LookupEmbedded("u1", sc, 5173, 7); !errors.Is(err, ErrNotFound) {
		t.Fatal("registration resurrected revoked grant")
	}
}
