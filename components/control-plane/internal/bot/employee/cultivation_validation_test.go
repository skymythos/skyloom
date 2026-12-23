package employee

import (
	"context"
	"errors"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// failingCultivationStore 用于证明草稿依赖失败会原样返回，而不是被当成“没有草稿”。
type failingCultivationStore struct {
	loadErr error
	txErr   error
}

func (s failingCultivationStore) Load(context.Context, string) (Cultivation, error) {
	return Cultivation{}, s.loadErr
}

func (s failingCultivationStore) Transaction(context.Context, string, func(CultivationTransaction) error) error {
	return s.txErr
}

func TestCultivationTargetRejectsUnauthorizedAndUnreadyEmployees(t *testing.T) {
	store := newMemoryEmployeeStore(testEmployee("alice", "ws"))
	private := testEmployee("alice", "")
	private.EmployeeID = "private"
	root := testEmployee("alice", "ws")
	root.EmployeeID, root.Kind = "root", Root
	unready := testEmployee("alice", "ws")
	unready.EmployeeID, unready.Configuration = "unready", nil
	for _, value := range []Instance{private, root, unready} {
		store.rows[value.EmployeeID] = value
	}
	service, _ := newCultivationService(store)
	scope := ExecutionScope{WorkspaceID: "ws"}
	cases := []struct {
		name    string
		service *Service
		p       iam.Principal
		id      string
		scope   ExecutionScope
		want    error
	}{
		{"anonymous", service, iam.Principal{}, "emp", scope, ErrForbidden},
		{"service user", service, iam.Principal{SubjectID: "bot", Kind: iam.UserKindService}, "emp", scope, ErrForbidden},
		{"missing store", New(Config{}), iam.Principal{SubjectID: "alice"}, "emp", scope, ErrUnavailable},
		{"foreign workspace", service, iamPrincipal("alice", ""), "emp", scope, ErrForbidden},
		{"private employee", service, iamPrincipal("bob", "ws"), "private", scope, ErrNotFound},
		{"project without workspace", service, iamPrincipal("alice", "ws"), "emp", ExecutionScope{ProjectID: "p"}, ErrInvalid},
		{"unknown audience", service, iamPrincipal("alice", "ws"), "emp", ExecutionScope{WorkspaceID: "ws", AudienceKind: "team"}, ErrInvalid},
		{"group without id", service, iamPrincipal("alice", "ws"), "emp", ExecutionScope{WorkspaceID: "ws", AudienceKind: "group"}, ErrInvalid},
		{"root employee", service, iamPrincipal("alice", "ws"), "root", scope, ErrInvalid},
		{"unconfigured employee", service, iamPrincipal("alice", "ws"), "unready", scope, ErrNotReady},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := c.service.CultivationGet(t.Context(), c.p, c.id, c.scope); !errors.Is(err, c.want) {
				t.Fatalf("cultivation get error = %v, want %v", err, c.want)
			}
		})
	}
}

func TestCultivationTargetReportsMissingPortAndStoreFailure(t *testing.T) {
	store := newMemoryEmployeeStore(testEmployee("alice", "ws"))
	alice, scope := iamPrincipal("alice", "ws"), ExecutionScope{WorkspaceID: "ws"}
	if _, err := New(Config{Store: store}).CultivationGet(t.Context(), alice, "emp", scope); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("missing cultivation store = %v", err)
	}
	loadErr := errors.New("cultivation database unavailable")
	service := New(Config{Store: store, Cultivation: failingCultivationStore{loadErr: loadErr}})
	if _, err := service.CultivationGet(t.Context(), alice, "emp", scope); !errors.Is(err, loadErr) {
		t.Fatalf("load failure = %v", err)
	}
	saveErr := errors.New("cultivation transaction failed")
	service = New(Config{Store: store, Cultivation: failingCultivationStore{txErr: saveErr}})
	_, err := service.CultivationSave(t.Context(), alice, "save", CultivationSaveRequest{EmployeeID: "emp", Guidance: "补充边界", ExecutionScope: scope})
	if !errors.Is(err, saveErr) {
		t.Fatalf("transaction failure = %v", err)
	}
}

func TestCultivationSaveRejectsInvalidMaterialsAndIdempotencyConflicts(t *testing.T) {
	store := newMemoryEmployeeStore(testEmployee("alice", "ws"))
	service, cultivation := newCultivationService(store)
	alice, scope := iamPrincipal("alice", "ws"), ExecutionScope{WorkspaceID: "ws"}
	markdown := func(id, name, content string) CultivationMaterial {
		return CultivationMaterial{ID: id, Name: name, Kind: CultivationMaterialMarkdown, Content: content}
	}
	large := strings.Repeat("x", cultivationMaxMaterial)
	cases := []struct {
		name    string
		key     string
		request CultivationSaveRequest
	}{
		{"blank key", " ", CultivationSaveRequest{EmployeeID: "emp"}},
		{"long key", strings.Repeat("k", 201), CultivationSaveRequest{EmployeeID: "emp"}},
		{"duplicate material", "duplicate", CultivationSaveRequest{EmployeeID: "emp", Materials: []CultivationMaterial{markdown("a", "资料", "x"), markdown("a", "另一份", "y")}}},
		{"aggregate body", "aggregate", CultivationSaveRequest{EmployeeID: "emp", Materials: []CultivationMaterial{markdown("a", "一", large), markdown("b", "二", large), markdown("c", "三", large)}}},
		{"empty name", "name", CultivationSaveRequest{EmployeeID: "emp", Materials: []CultivationMaterial{markdown("a", "  ", "x")}}},
		{"unknown kind", "kind", CultivationSaveRequest{EmployeeID: "emp", Materials: []CultivationMaterial{{ID: "a", Name: "资料", Kind: "pdf"}}}},
		{"lark with body", "lark", CultivationSaveRequest{EmployeeID: "emp", Materials: []CultivationMaterial{{ID: "a", Name: "资料", Kind: CultivationMaterialLark, URL: "https://example.feishu.cn/docx/x", Content: "伪造正文"}}}},
		{"knowledge without document", "knowledge", CultivationSaveRequest{EmployeeID: "emp", Materials: []CultivationMaterial{{ID: "a", Name: "资料", Kind: CultivationMaterialKnowledge, KnowledgeBaseID: "kb"}}}},
		{"long guidance", "guidance", CultivationSaveRequest{EmployeeID: "emp", Guidance: strings.Repeat("界", cultivationMaxGuidance+1)}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			request := c.request
			request.ExecutionScope = scope
			if _, err := service.CultivationSave(t.Context(), alice, c.key, request); !errors.Is(err, ErrInvalid) {
				t.Fatalf("save error = %v", err)
			}
			if len(cultivation.rows) != 0 || len(cultivation.receipts) != 0 || store.rows["emp"].Revision != 1 {
				t.Fatalf("rejected save wrote state: rows=%#v receipts=%#v", cultivation.rows, cultivation.receipts)
			}
		})
	}

	request := CultivationSaveRequest{EmployeeID: "emp", Guidance: "补充审批边界", ExecutionScope: scope}
	first, err := service.CultivationSave(t.Context(), alice, "save", request)
	if err != nil || first.Revision != 1 {
		t.Fatalf("save = %#v %v", first, err)
	}
	if replay, err := service.CultivationSave(t.Context(), alice, "save", request); err != nil || replay.Revision != 1 {
		t.Fatalf("replay = %#v %v", replay, err)
	}
	request.Guidance = "改变后的说明"
	if _, err = service.CultivationSave(t.Context(), alice, "save", request); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("changed payload = %v", err)
	}
	request.ExpectedRevision = 0
	if _, err = service.CultivationSave(t.Context(), alice, "stale", request); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale revision = %v", err)
	}
	if store.rows["emp"].Revision != 1 {
		t.Fatal("rejected save changed employee")
	}
}

func TestCultivationEditMergesFieldsAndRejectsUnknownChanges(t *testing.T) {
	store := newMemoryEmployeeStore(testEmployee("alice", "ws"))
	service, cultivation := newCultivationService(store)
	alice, scope := iamPrincipal("alice", "ws"), ExecutionScope{WorkspaceID: "ws"}
	state, err := service.CultivationPropose(t.Context(), alice, "propose", CultivationProposeRequest{
		EmployeeID: "emp", ExpectedEmployeeRevision: 1, ExecutionScope: scope,
		Changes: []CultivationProposal{{Target: CultivationTargetRole, Title: "初始标题", After: "new instructions"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	state, err = service.CultivationVerify(t.Context(), alice, "verify", CultivationVerifyRequest{EmployeeID: "emp", ExpectedRevision: state.Revision, ExecutionScope: scope})
	if err != nil || !state.Changes[0].Verified {
		t.Fatalf("verify = %#v %v", state, err)
	}
	change := state.Changes[0]
	if _, err = service.CultivationEdit(t.Context(), alice, "unknown", CultivationEditRequest{EmployeeID: "emp", ExpectedRevision: state.Revision, Changes: []CultivationChange{{ID: "missing", Selected: true}}, ExecutionScope: scope}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown change = %v", err)
	}
	if _, err = service.CultivationEdit(t.Context(), alice, "empty-body", CultivationEditRequest{EmployeeID: "emp", ExpectedRevision: state.Revision, Changes: []CultivationChange{{ID: change.ID, After: "", Selected: true}}, ExecutionScope: scope}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty body = %v", err)
	}
	if cultivation.rows["emp"].Revision != state.Revision {
		t.Fatal("rejected edit advanced draft")
	}
	edited, err := service.CultivationEdit(t.Context(), alice, "edit", CultivationEditRequest{
		EmployeeID: "emp", ExpectedRevision: state.Revision, ExecutionScope: scope,
		Changes: []CultivationChange{{ID: change.ID, Title: "  新标题  ", After: "new instructions 2", Tools: []string{" a ", "a", "b", strings.Repeat("x", 121)}, Selected: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	value := edited.Changes[0]
	if value.Title != "新标题" || value.After != "new instructions 2" || len(value.Tools) != 2 || value.Tools[0] != "a" || value.Tools[1] != "b" || value.Verified || len(value.ValidationErrors) != 0 {
		t.Fatalf("edited change = %#v", value)
	}
	deselected, err := service.CultivationEdit(t.Context(), alice, "deselect", CultivationEditRequest{
		EmployeeID: "emp", ExpectedRevision: edited.Revision, ExecutionScope: scope,
		Changes: []CultivationChange{{ID: change.ID, After: "new instructions 2", Selected: false}},
	})
	if err != nil || deselected.Changes[0].Selected || deselected.Changes[0].Title != "新标题" || len(deselected.Changes[0].Tools) != 2 {
		t.Fatalf("deselect = %#v %v", deselected, err)
	}
}
