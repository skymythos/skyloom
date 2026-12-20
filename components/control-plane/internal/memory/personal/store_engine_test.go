package personalmemory_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/records"
	memory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	memorytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/personalmemory"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
)

func nativeRequest() memory.DistillationRequest {
	return memory.DistillationRequest{
		Job:      memory.DistillationJob{ID: "delivery-one", UserID: "alice", EvidenceIDs: []string{"evidence-one"}},
		Evidence: []memory.MemoryEvidence{{ID: "evidence-one", UserID: "alice", Title: "Tests", Content: "Run tests before submitting changes."}},
	}
}

func TestNativeDeliveryConcurrentReplayKeepsCorrectionAndDeletion(t *testing.T) {
	_, _, engine, s, _ := memorytest.NativeService(t)
	request := nativeRequest()
	first, err := engine.Distill(t.Context(), request)
	if err != nil || len(first) != 1 {
		t.Fatalf("initial: %+v %v", first, err)
	}
	scope := store.Scope{Owner: "alice", Kind: "personal"}.Normalize()
	existing, err := s.GetByID(t.Context(), scope, first[0].NativeID)
	if err != nil {
		t.Fatal(err)
	}
	existing.BodyMarkdown = "User correction"
	existing.Enabled = false
	if existing.Metadata == nil {
		existing.Metadata = map[string]any{}
	}
	existing.Metadata["enabled"] = false
	updated, err := s.Upsert(t.Context(), store.UpsertCommand{
		Scope:            scope,
		ExpectedRevision: existing.Revision,
		Document:         existing,
	})
	if err != nil {
		t.Fatal(err)
	}
	var workers sync.WaitGroup
	for range 4 {
		workers.Go(func() {
			replay, err := engine.Distill(t.Context(), request)
			if err != nil || len(replay) != 1 || replay[0].Content != "User correction" {
				t.Errorf("replay: %+v %v", replay, err)
			}
		})
	}
	workers.Wait()
	current, err := s.GetByID(t.Context(), scope, first[0].NativeID)
	if err != nil || current.Metadata["enabled"] != false {
		t.Fatalf("manual disable lost: %+v %v", current, err)
	}
	if err = s.Delete(t.Context(), scope, first[0].NativeID, updated.Revision, store.Actor{ID: "alice"}); err != nil {
		t.Fatal(err)
	}
	replay, err := engine.Distill(t.Context(), request)
	if err != nil || len(replay) != 0 {
		t.Fatalf("deleted memory resurrected: %+v %v", replay, err)
	}
	request.Evidence[0].Content = "Changed evidence"
	if _, err = engine.Distill(t.Context(), request); !errors.Is(err, memory.ErrRevisionConflict) {
		t.Fatalf("changed delivery accepted: %v", err)
	}
}

func TestNativeDeliveryPauseAndCrossUserEvidence(t *testing.T) {
	_, _, engine, s, _ := memorytest.NativeService(t)
	engine.SetEnabled(func(context.Context) (bool, error) { return false, nil })
	request := nativeRequest()
	if _, err := engine.Distill(t.Context(), request); !errors.Is(err, memory.ErrMemoryDisabled) {
		t.Fatal(err)
	}
	engine.SetEnabled(nil)
	request.Evidence[0].UserID = "bob"
	if _, err := engine.Distill(t.Context(), request); !errors.Is(err, memory.ErrInvalid) {
		t.Fatal(err)
	}
	page, err := s.ListPage(t.Context(), store.Scope{Owner: "alice", Kind: "personal"}.Normalize(), store.ListQuery{IncludeHidden: true})
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("unauthorized evidence written: %+v %v", page.Items, err)
	}
}

func TestNativeDeliveryRecoversAfterBusinessTransactionRollback(t *testing.T) {
	_, _, engine, s, recStore := memorytest.NativeService(t)
	request := nativeRequest()
	abort := errors.New("business receipt rollback")
	var identifier string
	err := recStore.WithLock(t.Context(), "outer-business-delivery", func(tx *records.Store) error {
		interrupted, err := memory.NewStoreEngine(s, tx)
		if err != nil {
			return err
		}
		drafts, err := interrupted.Distill(t.Context(), request)
		if err != nil {
			return err
		}
		identifier = drafts[0].NativeID
		return abort
	})
	if !errors.Is(err, abort) {
		t.Fatal(err)
	}
	scope := store.Scope{Owner: "alice", Kind: "personal"}.Normalize()
	doc, err := s.GetByID(t.Context(), scope, identifier)
	if err != nil {
		t.Fatal(err)
	}
	doc.BodyMarkdown = "Manual correction during retry"
	doc.Enabled = false
	doc.Metadata["enabled"] = false
	if _, err = s.Upsert(t.Context(), store.UpsertCommand{Scope: scope, ExpectedRevision: doc.Revision, Document: doc}); err != nil {
		t.Fatal(err)
	}
	recovered, err := engine.Distill(t.Context(), request)
	if err != nil || len(recovered) != 1 || recovered[0].NativeID != identifier || recovered[0].Content != "Manual correction during retry" {
		t.Fatalf("recovery: %+v %v", recovered, err)
	}
	rows, err := s.ListPage(t.Context(), scope, store.ListQuery{IncludeHidden: true})
	if err != nil || len(rows.Items) != 1 || rows.Items[0].Metadata["enabled"] != false {
		t.Fatalf("retry duplicated/reactivated memory: %+v %v", rows.Items, err)
	}
}

func TestNativeDeliveryPreservesSourceExpiryAndRejectsChangedProvenance(t *testing.T) {
	_, _, engine, s, _ := memorytest.NativeService(t)
	request := nativeRequest()
	request.Job.WorkspaceID = "ws"
	request.Evidence[0].Source = memory.Source{Kind: "role_invocation", URI: "conversation:c/turn:t"}
	expires := time.Now().UTC().AddDate(0, 0, 10)
	request.Evidence[0].ExpiresAt = &expires
	drafts, err := engine.Distill(t.Context(), request)
	if err != nil || len(drafts) != 1 {
		t.Fatalf("delivery: %+v %v", drafts, err)
	}
	entry, err := s.GetByID(t.Context(), store.Scope{Owner: "alice", Kind: "personal"}.Normalize(), drafts[0].NativeID)
	if err != nil {
		t.Fatal(err)
	}
	source, ok := entry.Metadata["source"].(memory.Source)
	var kindMatch bool
	if ok {
		kindMatch = source.Kind == "role_invocation" && source.WorkspaceID == "ws" && source.URI == "conversation:c/turn:t"
	} else if m, isMap := entry.Metadata["source"].(map[string]any); isMap {
		kindMatch = m["kind"] == "role_invocation" && m["workspaceId"] == "ws" && m["uri"] == "conversation:c/turn:t"
	}
	if !kindMatch || entry.ExpiresAt == nil || entry.ExpiresAt.UTC().Format("2006-01-02") != expires.UTC().Format("2006-01-02") {
		t.Fatalf("source/expiry lost: %+v", entry)
	}
	request.Evidence[0].Source.URI = "conversation:c/turn:other"
	if _, err = engine.Distill(t.Context(), request); !errors.Is(err, memory.ErrRevisionConflict) {
		t.Fatalf("changed source accepted: %v", err)
	}
}
