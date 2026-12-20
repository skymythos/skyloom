package knowledge_test

import (
	"context"
	"errors"
	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	"testing"
)

func TestGroupContentDeletionKeepsAdjacentGroupsAndPrivateSources(t *testing.T) {
	store := knowledge.NewMemorySourceObjectStore()
	for _, key := range []string{"org/groupchats/group-a/events/a", "org/groupchats/group-a/orphan", "org/groupchats/group-ab/events/b", "org/groupchats/group-b/events/b", "org/knowledge/private", "org/group-progress/exec-a/body/old", "org/group-progress/exec-ab/body/other", "org/work-reports/root-a/old", "org/work-reports/root-ab/other"} {
		knowledge.SourceStoreValues(store)[key] = []byte("body")
	}
	for _, remove := range []func(context.Context, string) error{store.DeleteGroupContent, store.DeleteGroupExecutionContent, store.DeleteGroupWorkContent} {
		if err := remove(t.Context(), "../private"); !errors.Is(err, knowledge.ErrInvalid) {
			t.Fatal(err)
		}
	}
	if err := store.DeleteGroupContent(t.Context(), "group-a"); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteGroupExecutionContent(t.Context(), "exec-a"); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteGroupWorkContent(t.Context(), "root-a"); err != nil {
		t.Fatal(err)
	}
	if len(knowledge.SourceStoreValues(store)) != 5 {
		t.Fatalf("unexpected remaining objects: %v", knowledge.SourceStoreValues(store))
	}
	for _, key := range []string{"org/groupchats/group-ab/events/b", "org/groupchats/group-b/events/b", "org/knowledge/private", "org/group-progress/exec-ab/body/other", "org/work-reports/root-ab/other"} {
		if _, ok := knowledge.SourceStoreValues(store)[key]; !ok {
			t.Errorf("unrelated object deleted: %s", key)
		}
	}
	if err := store.DeleteGroupContent(t.Context(), "group-a"); err != nil {
		t.Fatal(err)
	}
}

func TestGroupContentDeletionRejectsInvalidIDsAndCancellation(t *testing.T) {
	store := knowledge.NewMemorySourceObjectStore()
	knowledge.SourceStoreValues(store)["org/groupchats/group-a/body"] = []byte("retained")
	for _, id := range []string{"", "a/b", "a\\b", ".", "..", "a\x00b", "a\nb"} {
		if err := store.DeleteGroupContent(t.Context(), id); !errors.Is(err, knowledge.ErrInvalid) {
			t.Errorf("%q: %v", id, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := store.DeleteGroupContent(ctx, "group-a"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if len(knowledge.SourceStoreValues(store)) != 1 {
		t.Fatal("canceled deletion removed objects")
	}
}
