package agentconversation

import (
	"errors"
	"slices"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type purgeReceiptOutcome struct {
	value any
	err   error
}

func TestProjectPurgeConcurrentReplayAndRestartKeepCompleteConversationReceipt(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	first := createThreadFixture(t, s, threadCreateRequest(p, parent, "first-thread"))
	second := createThreadFixture(t, s, threadCreateRequest(p, parent, "second-thread"))
	expected := []string{parent.ID, first.ID, second.ID}
	slices.Sort(expected)
	p = archivePurgeFixture(t, s, p)
	removing, finishRemoval := make(chan struct{}), make(chan struct{})
	s.SetProjectPurgeWorkspace(&purgeTestWorkspace{remove: func(ProjectPurgePlan) error {
		close(removing)
		<-finishRemoval
		return nil
	}})
	q := purgeRequest(p)
	outcomes := make(chan purgeReceiptOutcome, 4)
	go func() { value, err := s.ProjectOperation(t.Context(), q); outcomes <- purgeReceiptOutcome{value, err} }()
	<-removing
	started := make(chan struct{}, 3)
	for range 3 {
		go func() {
			started <- struct{}{}
			value, err := s.ProjectOperation(t.Context(), q)
			outcomes <- purgeReceiptOutcome{value, err}
		}()
	}
	for range 3 {
		<-started
	}
	close(finishRemoval)
	for range 4 {
		outcome := <-outcomes
		assertCompletePurgeReceipt(t, outcome.value, outcome.err, p.ID, expected)
	}
	value, err := s.ProjectOperation(t.Context(), q)
	assertCompletePurgeReceipt(t, value, err, p.ID, expected)
	root, owner := s.root, s.owner
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(root, owner)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	value, err = reopened.ProjectOperation(t.Context(), q)
	assertCompletePurgeReceipt(t, value, err, p.ID, expected)
	assertChangedPurgeIdentityRejected(t, reopened, q)
}

func assertCompletePurgeReceipt(t *testing.T, value any, err error, project string, expected []string) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	result := value.(api.ProjectPurgeResult)
	if !result.Purged || result.ProjectID != project || !slices.Equal(result.ConversationIDs, expected) {
		t.Fatalf("incomplete or unstable purge receipt: %+v want=%v", result, expected)
	}
}

func assertChangedPurgeIdentityRejected(t *testing.T, s *Store, q api.Request) {
	t.Helper()
	for _, change := range []func(*api.Request){
		func(q *api.Request) { q.IdempotencyKey += "-different" },
		func(q *api.Request) { q.ExpectedRevision++ },
		func(q *api.Request) { q.Value = encode(api.ProjectPurgeRequest{ConfirmName: "different"}) },
	} {
		different := q
		change(&different)
		if _, err := s.ProjectOperation(t.Context(), different); !errors.Is(err, ErrConflict) {
			t.Fatalf("different purge identity accepted after completion: %v", err)
		}
	}
}
