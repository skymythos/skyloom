package employee

import (
	"context"
	"errors"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type feedbackStoreFixture struct {
	byKey        map[string]Feedback
	fingerprints map[string]string
	rows         []Feedback
	lastAuthor   string
	lastEmployee string
	saves        int
	err          error
}

func newFeedbackStoreFixture(rows ...Feedback) *feedbackStoreFixture {
	return &feedbackStoreFixture{byKey: map[string]Feedback{}, fingerprints: map[string]string{}, rows: rows}
}

func (f *feedbackStoreFixture) SaveFeedback(_ context.Context, author, key, fingerprint string, value Feedback) (Feedback, error) {
	f.saves++
	if f.err != nil {
		return Feedback{}, f.err
	}
	index := author + "\x00" + key
	if existing, ok := f.byKey[index]; ok {
		if f.fingerprints[index] != fingerprint {
			return Feedback{}, ErrIdempotencyConflict
		}
		return existing, nil
	}
	f.byKey[index], f.fingerprints[index] = value, fingerprint
	f.rows = append(f.rows, value)
	return value, nil
}

func (f *feedbackStoreFixture) ListFeedback(_ context.Context, employeeID, author string, page, size int) ([]Feedback, int, error) {
	f.lastEmployee, f.lastAuthor = employeeID, author
	if f.err != nil {
		return nil, 0, f.err
	}
	matched := []Feedback{}
	for _, row := range f.rows {
		if row.EmployeeID != employeeID && row.SourceEmployeeID != employeeID {
			continue
		}
		if author != "" && row.AuthorUserID != author {
			continue
		}
		matched = append(matched, row)
	}
	start := min((page-1)*size, len(matched))
	return matched[start:min(start+size, len(matched))], len(matched), nil
}

type feedbackRecordsFixture struct {
	record     WorkRecord
	err        error
	calls      int
	employeeID string
	recordID   string
}

func (f *feedbackRecordsFixture) FeedbackWorkRecord(_ context.Context, _ iam.Principal, employeeID, recordID string, _ ExecutionScope) (WorkRecord, error) {
	f.calls++
	f.employeeID, f.recordID = employeeID, recordID
	return f.record, f.err
}

type sharedFeedbackStore struct {
	*memoryEmployeeStore
	shared Instance
	err    error
}

func (s sharedFeedbackStore) FindSharedEmployee(context.Context, string, string) (Instance, error) {
	return s.shared, s.err
}

func feedbackRequest() FeedbackSubmitRequest {
	return FeedbackSubmitRequest{EmployeeID: "emp", Content: "这次结果可用，但需要补充引用", ExecutionScope: ExecutionScope{WorkspaceID: "ws"}}
}

func TestSubmitFeedbackPersistsPrivateRecordWithoutChangingEmployee(t *testing.T) {
	employee := testEmployee("alice", "ws")
	store := newMemoryEmployeeStore(employee)
	records := &feedbackRecordsFixture{record: WorkRecord{EvidenceID: "evidence-1", WorkID: "work-1"}}
	feedbackStore := newFeedbackStoreFixture()
	service := New(Config{Store: store, Feedback: feedbackStore, FeedbackRecords: records})

	request := feedbackRequest()
	request.WorkRecordID = "evidence-1"
	result, err := service.SubmitFeedback(t.Context(), iamPrincipal("alice", "ws"), "feedback-1", request)
	if err != nil {
		t.Fatal(err)
	}
	if result.ID == "" || result.AuthorUserID != "alice" || result.WorkspaceID != "ws" || result.WorkRecordID != "evidence-1" {
		t.Fatalf("feedback = %#v", result)
	}
	if records.calls != 1 || records.employeeID != "emp" || records.recordID != "evidence-1" {
		t.Fatalf("work record check = %#v", records)
	}
	if feedbackStore.saves != 1 || len(feedbackStore.rows) != 1 {
		t.Fatalf("feedback store = %#v", feedbackStore)
	}
	saved := store.rows["emp"]
	if saved.Revision != employee.Revision || saved.Configuration.Instructions != employee.Configuration.Instructions {
		t.Fatalf("feedback changed employee: %#v", saved)
	}
}

func TestSubmitFeedbackIsIdempotentAndRejectsChangedPayload(t *testing.T) {
	feedbackStore := newFeedbackStoreFixture()
	service := New(Config{Store: newMemoryEmployeeStore(testEmployee("alice", "ws")), Feedback: feedbackStore})
	alice := iamPrincipal("alice", "ws")
	first, err := service.SubmitFeedback(t.Context(), alice, "same-key", feedbackRequest())
	if err != nil {
		t.Fatal(err)
	}
	replay, err := service.SubmitFeedback(t.Context(), alice, "same-key", feedbackRequest())
	if err != nil || replay.ID != first.ID {
		t.Fatalf("replay = %#v %v", replay, err)
	}
	request := feedbackRequest()
	request.Content = "不同的反馈正文"
	if _, err = service.SubmitFeedback(t.Context(), alice, "same-key", request); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("changed payload error = %v", err)
	}
}

func TestFeedbackListFiltersByMaintainerAndAuthor(t *testing.T) {
	employee := testEmployee("alice", "ws")
	hire := testEmployee("alice", "")
	hire.EmployeeID, hire.ReadOnly = "hire", true
	feedbackStore := newFeedbackStoreFixture(
		Feedback{ID: "a", EmployeeID: "emp", AuthorUserID: "alice", Content: "owner feedback"},
		Feedback{ID: "b", EmployeeID: "emp", AuthorUserID: "bob", Content: "member feedback"},
		Feedback{ID: "c", EmployeeID: "hire", AuthorUserID: "alice", Content: "hire feedback"},
	)
	service := New(Config{Store: newMemoryEmployeeStore(employee, hire), Feedback: feedbackStore})

	all, err := service.FeedbackList(t.Context(), iamPrincipal("alice", "ws"), FeedbackQuery{EmployeeID: "emp", ExecutionScope: ExecutionScope{WorkspaceID: "ws"}, Page: 1, Size: 20})
	if err != nil || all.Total != 2 || feedbackStore.lastAuthor != "" {
		t.Fatalf("maintainer list = %#v author=%q err=%v", all, feedbackStore.lastAuthor, err)
	}
	own, err := service.FeedbackList(t.Context(), iamPrincipal("alice", "ws"), FeedbackQuery{EmployeeID: "hire", Page: 1, Size: 20})
	if err != nil || own.Total != 1 || own.Items[0].AuthorUserID != "alice" || feedbackStore.lastAuthor != "alice" {
		t.Fatalf("hire list = %#v author=%q err=%v", own, feedbackStore.lastAuthor, err)
	}
	if _, err = service.FeedbackList(t.Context(), iamPrincipal("carol", ""), FeedbackQuery{EmployeeID: "emp", Page: 1, Size: 20}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign list error = %v", err)
	}
}

func TestSubmitFeedbackValidatesWorkRecordAndContent(t *testing.T) {
	records := &feedbackRecordsFixture{err: ErrNotFound}
	service := New(Config{Store: newMemoryEmployeeStore(testEmployee("alice", "ws")), Feedback: newFeedbackStoreFixture(), FeedbackRecords: records})
	request := feedbackRequest()
	request.WorkRecordID = "missing"
	if _, err := service.SubmitFeedback(t.Context(), iamPrincipal("alice", "ws"), "key", request); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing work record error = %v", err)
	}
	request.WorkRecordID, request.Content = "", "  "
	if _, err := service.SubmitFeedback(t.Context(), iamPrincipal("alice", "ws"), "key", request); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty content error = %v", err)
	}
}

func TestSubmitFeedbackResolvesSharedSourceEmployee(t *testing.T) {
	hire := testEmployee("bob", "")
	hire.EmployeeID, hire.ReadOnly = "hire", true
	hire.SourceAssetID, hire.SourceVersion = "asset", "1.0.0"
	store := sharedFeedbackStore{memoryEmployeeStore: newMemoryEmployeeStore(hire), shared: Instance{EmployeeID: "source"}}
	feedbackStore := newFeedbackStoreFixture()
	service := New(Config{Store: store, Feedback: feedbackStore})

	request := FeedbackSubmitRequest{EmployeeID: "hire", Content: "外部使用反馈"}
	result, err := service.SubmitFeedback(t.Context(), iamPrincipal("bob", ""), "external", request)
	if err != nil {
		t.Fatal(err)
	}
	if result.SourceEmployeeID != "source" || result.AuthorUserID != "bob" {
		t.Fatalf("feedback = %#v", result)
	}
}
