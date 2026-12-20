package employee

import (
	"errors"
	"strings"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func newCultivationService(store *memoryEmployeeStore) (*Service, *memoryCultivationStore) {
	cultivation := newMemoryCultivationStore()
	return New(Config{
		Store:          store,
		Cultivation:    cultivation,
		Planner:        fixedPlanner{changes: []CultivationChange{{Target: CultivationTargetRole, Title: "职责更新", After: "new instructions", Sources: []string{"mat"}}}},
		SkillPublisher: fixedSkillPublisher{},
		Now:            func() time.Time { return time.Unix(0, 0).UTC() },
	}), cultivation
}

func memberPrincipal(id string) iam.Principal {
	return iam.Principal{SubjectID: id, Memberships: []iam.Membership{{UserID: id, WorkspaceID: "ws", Role: iam.WorkspaceMember}}}
}

func TestCultivationSharedMemberMaintainsDefinitionWithCAS(t *testing.T) {
	store := newMemoryEmployeeStore(testEmployee("alice", "ws"))
	service, cultivation := newCultivationService(store)
	bob := memberPrincipal("bob")

	view, err := service.Get(t.Context(), bob, "emp", ExecutionScope{WorkspaceID: "ws"})
	if err != nil || !view.CanMaintain || !view.CanTrain {
		t.Fatalf("shared visibility = %#v %v", view, err)
	}
	state, err := service.CultivationGet(t.Context(), bob, "emp", ExecutionScope{WorkspaceID: "ws"})
	if err != nil || state.Revision != 0 || state.BaseEmployeeRevision != 1 {
		t.Fatalf("initial state = %#v %v", state, err)
	}
	state, err = service.CultivationSave(t.Context(), bob, "save", CultivationSaveRequest{EmployeeID: "emp", ExpectedRevision: 0, Materials: []CultivationMaterial{{ID: "mat", Kind: CultivationMaterialMarkdown, Name: "SOP", Content: "正文"}}, Guidance: "补充审批边界", ExecutionScope: ExecutionScope{WorkspaceID: "ws"}})
	if err != nil || state.Revision != 1 || len(state.Materials) != 1 {
		t.Fatalf("save = %#v %v", state, err)
	}
	if cultivation.rows["emp"].AuthoringWorkspaceID != "ws" {
		t.Fatalf("cultivation authoring workspace = %#v", cultivation.rows["emp"])
	}
	state, err = service.CultivationPrepare(t.Context(), bob, "prepare", CultivationPrepareRequest{EmployeeID: "emp", ExpectedRevision: 1, ExpectedEmployeeRevision: 1, ExecutionScope: ExecutionScope{WorkspaceID: "ws"}})
	if err != nil || state.Revision != 2 || len(state.Changes) != 1 || state.BaseEmployeeRevision != 1 {
		t.Fatalf("prepare = %#v %v", state, err)
	}
	change := state.Changes[0]
	state, err = service.CultivationEdit(t.Context(), bob, "edit", CultivationEditRequest{EmployeeID: "emp", ExpectedRevision: 2, Changes: []CultivationChange{{ID: change.ID, Title: change.Title, After: "edited instructions", Selected: true}}, ExecutionScope: ExecutionScope{WorkspaceID: "ws"}})
	if err != nil || state.Changes[0].After != "edited instructions" || state.Changes[0].Verified {
		t.Fatalf("edit = %#v %v", state, err)
	}
	state, err = service.CultivationVerify(t.Context(), bob, "verify", CultivationVerifyRequest{EmployeeID: "emp", ExpectedRevision: 3, ExecutionScope: ExecutionScope{WorkspaceID: "ws"}})
	if err != nil || !state.Changes[0].Verified {
		t.Fatalf("verify = %#v %v", state, err)
	}
	state, err = service.CultivationApply(t.Context(), bob, "apply", CultivationApplyRequest{EmployeeID: "emp", ExpectedRevision: 4, ExpectedEmployeeRevision: 1, ExecutionScope: ExecutionScope{WorkspaceID: "ws"}})
	if err != nil || state.BaseEmployeeRevision != 2 || len(state.Changes) != 0 {
		t.Fatalf("apply = %#v %v", state, err)
	}
	updated := store.rows["emp"]
	if updated.Configuration.Instructions != "edited instructions" || updated.Revision != 2 || updated.LastEditorUserID != "bob" {
		t.Fatalf("employee config = %#v", updated)
	}
	prepareRequest := CultivationPrepareRequest{EmployeeID: "emp", ExpectedRevision: 1, ExpectedEmployeeRevision: 1, ExecutionScope: ExecutionScope{WorkspaceID: "ws"}}
	replayed, err := service.CultivationPrepare(t.Context(), bob, "prepare", prepareRequest)
	if err != nil || replayed.Revision != 2 || len(replayed.Changes) != 1 {
		t.Fatalf("prepare replay = %#v %v", replayed, err)
	}
	applyRequest := CultivationApplyRequest{EmployeeID: "emp", ExpectedRevision: 4, ExpectedEmployeeRevision: 1, ExecutionScope: ExecutionScope{WorkspaceID: "ws"}}
	replayed, err = service.CultivationApply(t.Context(), bob, "apply", applyRequest)
	if err != nil || replayed.Revision != 5 || len(replayed.Changes) != 0 {
		t.Fatalf("apply replay = %#v %v", replayed, err)
	}
}

func TestCultivationRejectsStaleRevisionAndReadOnlyHire(t *testing.T) {
	store := newMemoryEmployeeStore(testEmployee("alice", "ws"))
	service, _ := newCultivationService(store)
	if _, err := service.CultivationSave(t.Context(), memberPrincipal("bob"), "stale", CultivationSaveRequest{EmployeeID: "emp", ExpectedRevision: 9, ExecutionScope: ExecutionScope{WorkspaceID: "ws"}}); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale save = %v", err)
	}
	hired := testEmployee("alice", "")
	hired.ReadOnly = true
	store.rows["hired"] = hired
	if _, err := service.CultivationGet(t.Context(), iam.Principal{SubjectID: "alice"}, "hired", ExecutionScope{}); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("read only hire = %v", err)
	}
}

func TestCultivationVerificationClearsOnEditAndRejectsUnverifiedApply(t *testing.T) {
	store := newMemoryEmployeeStore(testEmployee("alice", "ws"))
	service, _ := newCultivationService(store)
	alice := iam.Principal{SubjectID: "alice", Memberships: []iam.Membership{{UserID: "alice", WorkspaceID: "ws", Role: iam.WorkspaceMember}}}
	scope := ExecutionScope{WorkspaceID: "ws"}
	saved, err := service.CultivationSave(t.Context(), alice, "save", CultivationSaveRequest{EmployeeID: "emp", Guidance: "补充边界", ExecutionScope: scope})
	if err != nil {
		t.Fatal(err)
	}
	state, err := service.CultivationPrepare(t.Context(), alice, "prepare", CultivationPrepareRequest{EmployeeID: "emp", ExpectedRevision: saved.Revision, ExpectedEmployeeRevision: 1, ExecutionScope: scope})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.CultivationApply(t.Context(), alice, "apply", CultivationApplyRequest{EmployeeID: "emp", ExpectedRevision: state.Revision, ExpectedEmployeeRevision: 1, ExecutionScope: scope}); !errors.Is(err, ErrNotReady) {
		t.Fatalf("unverified apply = %v", err)
	}
}

func TestCultivationMaterialLimits(t *testing.T) {
	tooMany := make([]CultivationMaterial, 41)
	for i := range tooMany {
		tooMany[i] = CultivationMaterial{ID: strings.Repeat("m", i+1), Kind: CultivationMaterialMarkdown, Name: "material", Content: "x"}
	}
	if _, err := normalizeMaterials(tooMany); !errors.Is(err, ErrInvalid) {
		t.Fatalf("too many = %v", err)
	}
	large := []CultivationMaterial{{ID: "a", Kind: CultivationMaterialMarkdown, Name: "large", Content: strings.Repeat("x", cultivationMaxMaterial+1)}}
	if _, err := normalizeMaterials(large); !errors.Is(err, ErrInvalid) {
		t.Fatalf("large = %v", err)
	}
	larkWithBody := []CultivationMaterial{{ID: "a", Kind: CultivationMaterialLark, Name: "lark", URL: "https://example.feishu.cn/docx/x", Content: "fabricated"}}
	if _, err := normalizeMaterials(larkWithBody); !errors.Is(err, ErrInvalid) {
		t.Fatalf("lark body = %v", err)
	}
}
