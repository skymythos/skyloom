package employee

import (
	"context"
	"errors"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// recordingFeedbackStore 记录服务端传给存储的分页与作者过滤条件。
type recordingFeedbackStore struct {
	items     []Feedback
	total     int
	page      int
	size      int
	author    string
	employee  string
	err       error
	saveCalls int
}

func (s *recordingFeedbackStore) SaveFeedback(context.Context, string, string, string, Feedback) (Feedback, error) {
	s.saveCalls++
	return Feedback{}, s.err
}

func (s *recordingFeedbackStore) ListFeedback(_ context.Context, employeeID, author string, page, size int) ([]Feedback, int, error) {
	s.employee, s.author, s.page, s.size = employeeID, author, page, size
	return s.items, s.total, s.err
}

func TestSubmitFeedbackRejectsInvalidRequestsBeforeWriting(t *testing.T) {
	store := newMemoryEmployeeStore(testEmployee("alice", "ws"))
	retired := testEmployee("alice", "ws")
	retired.EmployeeID, retired.Lifecycle = "retired", Retired
	root := testEmployee("alice", "ws")
	root.EmployeeID, root.Kind = "root", Root
	private := testEmployee("alice", "")
	private.EmployeeID = "private"
	for _, value := range []Instance{retired, root, private} {
		store.rows[value.EmployeeID] = value
	}
	feedback := newFeedbackStoreFixture()
	base := New(Config{Store: store, Feedback: feedback})
	alice, scope := iamPrincipal("alice", "ws"), ExecutionScope{WorkspaceID: "ws"}
	request := func() FeedbackSubmitRequest {
		return FeedbackSubmitRequest{EmployeeID: "emp", Content: "反馈正文", ExecutionScope: scope}
	}
	cases := []struct {
		name      string
		service   *Service
		principal iam.Principal
		key       string
		request   FeedbackSubmitRequest
		want      error
	}{
		{"blank key", base, alice, " ", request(), ErrInvalid},
		{"blank content", base, alice, "key", FeedbackSubmitRequest{EmployeeID: "emp", Content: "  ", ExecutionScope: scope}, ErrInvalid},
		{"long content", base, alice, "key", FeedbackSubmitRequest{EmployeeID: "emp", Content: strings.Repeat("x", feedbackContentLimit+1), ExecutionScope: scope}, ErrInvalid},
		{"missing employee", base, alice, "key", FeedbackSubmitRequest{Content: "反馈正文", ExecutionScope: scope}, ErrInvalid},
		{"workspace access", base, iamPrincipal("alice", ""), "key", request(), ErrForbidden},
		{"invisible employee", base, iamPrincipal("bob", "ws"), "key", FeedbackSubmitRequest{EmployeeID: "private", Content: "反馈正文", ExecutionScope: scope}, ErrNotFound},
		{"retired employee", base, alice, "key", FeedbackSubmitRequest{EmployeeID: "retired", Content: "反馈正文", ExecutionScope: scope}, ErrForbidden},
		{"root employee", base, alice, "key", FeedbackSubmitRequest{EmployeeID: "root", Content: "反馈正文", ExecutionScope: scope}, ErrForbidden},
		{"missing work record reader", New(Config{Store: store, Feedback: feedback}), alice, "key", FeedbackSubmitRequest{EmployeeID: "emp", Content: "反馈正文", WorkRecordID: "record", ExecutionScope: scope}, ErrUnavailable},
		{"missing feedback store", New(Config{Store: store}), alice, "key", request(), ErrUnavailable},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := c.service.SubmitFeedback(t.Context(), c.principal, c.key, c.request); !errors.Is(err, c.want) {
				t.Fatalf("submit error = %v, want %v", err, c.want)
			}
			if feedback.saves != 0 || store.rows["emp"].Revision != 1 || store.rows["retired"].Revision != 1 {
				t.Fatal("rejected feedback wrote state")
			}
		})
	}
}

func TestSubmitFeedbackResolvesSourceProvenance(t *testing.T) {
	hire := testEmployee("bob", "")
	hire.EmployeeID, hire.ReadOnly = "hire", true
	hire.SourceAssetID, hire.SourceVersion = "asset", "1.0.0"
	direct := hire
	direct.SourceEmployeeID = "source"
	boom := errors.New("shared employee lookup failed")
	cases := []struct {
		name       string
		store      Store
		employee   Instance
		wantSource string
		wantErr    error
	}{
		{"direct source", newMemoryEmployeeStore(direct), direct, "source", nil},
		{"store cannot map shared asset", newMemoryEmployeeStore(hire), hire, "", nil},
		{"shared source missing", sharedFeedbackStore{memoryEmployeeStore: newMemoryEmployeeStore(hire), shared: Instance{}, err: ErrNotFound}, hire, "", nil},
		{"shared source empty", sharedFeedbackStore{memoryEmployeeStore: newMemoryEmployeeStore(hire), shared: Instance{EmployeeID: ""}}, hire, "", nil},
		{"shared source self", sharedFeedbackStore{memoryEmployeeStore: newMemoryEmployeeStore(hire), shared: Instance{EmployeeID: "hire"}}, hire, "", nil},
		{"shared source found", sharedFeedbackStore{memoryEmployeeStore: newMemoryEmployeeStore(hire), shared: Instance{EmployeeID: "source"}}, hire, "source", nil},
		{"shared lookup failure", sharedFeedbackStore{memoryEmployeeStore: newMemoryEmployeeStore(hire), err: boom}, hire, "", boom},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			service := New(Config{Store: c.store, Feedback: newFeedbackStoreFixture()})
			result, err := service.SubmitFeedback(t.Context(), iamPrincipal("bob", ""), "feedback", FeedbackSubmitRequest{EmployeeID: c.employee.EmployeeID, Content: "外部反馈"})
			if !errors.Is(err, c.wantErr) || result.SourceEmployeeID != c.wantSource {
				t.Fatalf("feedback = %#v %v, want source %q err %v", result, err, c.wantSource, c.wantErr)
			}
		})
	}
}

func TestFeedbackListValidatesQueryAndPaging(t *testing.T) {
	store := newMemoryEmployeeStore(testEmployee("alice", "ws"))
	recording := &recordingFeedbackStore{}
	service := New(Config{Store: store, Feedback: recording})
	alice, scope := iamPrincipal("alice", "ws"), ExecutionScope{WorkspaceID: "ws"}
	for _, query := range []FeedbackQuery{
		{EmployeeID: " ", ExecutionScope: scope},
		{EmployeeID: "emp", ExecutionScope: scope, Size: -1},
		{EmployeeID: "emp", ExecutionScope: scope, Size: feedbackPageLimit + 1},
	} {
		if _, err := service.FeedbackList(t.Context(), alice, query); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid query %#v = %v", query, err)
		}
	}
	if _, err := New(Config{Store: store}).FeedbackList(t.Context(), alice, FeedbackQuery{EmployeeID: "emp", ExecutionScope: scope}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("missing feedback store = %v", err)
	}
	page, err := service.FeedbackList(t.Context(), alice, FeedbackQuery{EmployeeID: "emp", ExecutionScope: scope})
	if err != nil || page.Items == nil || recording.page != 1 || recording.size != 20 || recording.author != "" {
		t.Fatalf("maintainer page = %#v %v store=%#v", page, err, recording)
	}
	recording.items = []Feedback{{ID: "f", EmployeeID: "emp", AuthorUserID: "carol"}}
	recording.total = 1
	own, err := service.FeedbackList(t.Context(), iam.Principal{SubjectID: "carol", Memberships: []iam.Membership{{WorkspaceID: "ws", Role: iam.WorkspaceViewer}}}, FeedbackQuery{EmployeeID: "emp", ExecutionScope: scope, Page: 2, Size: 5})
	if err != nil || own.Total != 1 || recording.author != "carol" || recording.page != 2 || recording.size != 5 {
		t.Fatalf("member page = %#v %v store=%#v", own, err, recording)
	}
	private := testEmployee("alice", "")
	private.EmployeeID = "private"
	store.rows["private"] = private
	if _, err = service.FeedbackList(t.Context(), iamPrincipal("bob", "ws"), FeedbackQuery{EmployeeID: "private", ExecutionScope: scope}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("invisible employee = %v", err)
	}
}

func TestFeedbackListRejectsAnonymousAndStoreFailure(t *testing.T) {
	store := newMemoryEmployeeStore(testEmployee("alice", "ws"))
	if _, err := New(Config{Store: store, Feedback: newFeedbackStoreFixture()}).FeedbackList(t.Context(), iam.Principal{}, FeedbackQuery{EmployeeID: "emp"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("anonymous list = %v", err)
	}
	boom := errors.New("feedback list failed")
	service := New(Config{Store: store, Feedback: &recordingFeedbackStore{err: boom}})
	if _, err := service.FeedbackList(t.Context(), iamPrincipal("alice", "ws"), FeedbackQuery{EmployeeID: "emp", ExecutionScope: ExecutionScope{WorkspaceID: "ws"}}); !errors.Is(err, boom) {
		t.Fatalf("store failure = %v", err)
	}
}

func TestSetFeedbackRecordsEnforcesSingleBinding(t *testing.T) {
	records := &feedbackRecordsFixture{record: WorkRecord{EvidenceID: "record", WorkID: "work"}}
	store := newMemoryEmployeeStore(testEmployee("alice", "ws"))
	service := New(Config{Store: store, Feedback: newFeedbackStoreFixture()})
	if err := service.SetFeedbackRecords(nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("nil reader = %v", err)
	}
	if err := service.SetFeedbackRecords(records); err != nil {
		t.Fatalf("bind reader = %v", err)
	}
	if err := service.SetFeedbackRecords(records); !errors.Is(err, ErrInvalid) {
		t.Fatalf("duplicate reader = %v", err)
	}
	request := feedbackRequest()
	request.WorkRecordID = "record"
	if _, err := service.SubmitFeedback(t.Context(), iamPrincipal("alice", "ws"), "feedback", request); err != nil {
		t.Fatal(err)
	}
	if records.calls != 1 || records.employeeID != "emp" || records.recordID != "record" {
		t.Fatalf("work record check = %#v", records)
	}
}
