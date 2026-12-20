package employee

import (
	"context"
	"errors"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// countingPlanner 同时记录模型调用次数与入参，用于证明无效基线不会消耗规划调用。
type countingPlanner struct {
	changes []CultivationChange
	err     error
	calls   int
	last    CultivationPlanRequest
}

func (p *countingPlanner) PlanCultivation(_ context.Context, _ iam.Principal, request CultivationPlanRequest) ([]CultivationChange, error) {
	p.calls++
	p.last = request
	return p.changes, p.err
}

func TestCultivationPrepareRejectsInvalidBaselinesAndPlannerFailures(t *testing.T) {
	store := newMemoryEmployeeStore(testEmployee("alice", "ws"))
	cultivation := newMemoryCultivationStore()
	planner := &countingPlanner{}
	service := New(Config{Store: store, Cultivation: cultivation, Planner: planner, SkillPublisher: fixedSkillPublisher{}})
	alice, scope := iamPrincipal("alice", "ws"), ExecutionScope{WorkspaceID: "ws"}
	draft, err := service.CultivationSave(t.Context(), alice, "save", CultivationSaveRequest{EmployeeID: "emp", ExecutionScope: scope})
	if err != nil || draft.Revision != 1 {
		t.Fatalf("save draft = %#v %v", draft, err)
	}
	prepare := func(key string, draftRevision, employeeRevision uint64) (Cultivation, error) {
		return service.CultivationPrepare(t.Context(), alice, key, CultivationPrepareRequest{EmployeeID: "emp", ExpectedRevision: draftRevision, ExpectedEmployeeRevision: employeeRevision, ExecutionScope: scope})
	}
	if _, err = prepare("no-input", 1, 1); !errors.Is(err, ErrInvalid) || planner.calls != 0 {
		t.Fatalf("no readable input = %v calls=%d", err, planner.calls)
	}
	if _, err = prepare("stale-draft", 0, 1); !errors.Is(err, ErrRevisionConflict) || planner.calls != 0 {
		t.Fatalf("stale draft = %v calls=%d", err, planner.calls)
	}
	if _, err = prepare("stale-employee", 1, 9); !errors.Is(err, ErrRevisionConflict) || planner.calls != 0 {
		t.Fatalf("stale employee = %v calls=%d", err, planner.calls)
	}
	draft, err = service.CultivationSave(t.Context(), alice, "guidance", CultivationSaveRequest{EmployeeID: "emp", ExpectedRevision: 1, Guidance: "补充审批边界", ExecutionScope: scope})
	if err != nil || draft.Revision != 2 {
		t.Fatalf("guidance save = %#v %v", draft, err)
	}
	planErr := errors.New("model planning failed")
	planner.err = planErr
	if _, err = prepare("planner-error", 2, 1); !errors.Is(err, planErr) || planner.calls != 1 {
		t.Fatalf("planner failure = %v calls=%d", err, planner.calls)
	}
	planner.err, planner.changes = nil, []CultivationChange{{Target: "mcp", Title: "无效目标", After: "内容"}}
	if _, err = prepare("invalid-plan", 2, 1); !errors.Is(err, ErrInvalid) || planner.calls != 2 {
		t.Fatalf("invalid plan = %v calls=%d", err, planner.calls)
	}
	if cultivation.rows["emp"].Revision != 2 || store.rows["emp"].Revision != 1 {
		t.Fatal("failed preparation wrote draft or employee")
	}
}

func TestCultivationPreparePublishesPlannedSkillOnApply(t *testing.T) {
	store := newMemoryEmployeeStore(testEmployee("alice", "ws"))
	service := New(Config{
		Store:          store,
		Cultivation:    newMemoryCultivationStore(),
		Planner:        &countingPlanner{changes: []CultivationChange{{Target: CultivationTargetSkill, Title: "新增 SOP", After: "按步骤核对来源", Sources: []string{"mat"}}}},
		SkillPublisher: fixedSkillPublisher{},
	})
	alice, scope := iamPrincipal("alice", "ws"), ExecutionScope{WorkspaceID: "ws"}
	if _, err := service.CultivationSave(t.Context(), alice, "save", CultivationSaveRequest{EmployeeID: "emp", Guidance: "补充 SOP", ExecutionScope: scope}); err != nil {
		t.Fatal(err)
	}
	state, err := service.CultivationPrepare(t.Context(), alice, "prepare", CultivationPrepareRequest{EmployeeID: "emp", ExpectedRevision: 1, ExpectedEmployeeRevision: 1, ExecutionScope: scope})
	if err != nil || state.Revision != 2 || len(state.Changes) != 1 || state.BaseEmployeeRevision != 1 {
		t.Fatalf("prepare = %#v %v", state, err)
	}
	change := state.Changes[0]
	state, err = service.CultivationVerify(t.Context(), alice, "verify", CultivationVerifyRequest{EmployeeID: "emp", ExpectedRevision: state.Revision, ExecutionScope: scope})
	if err != nil || !state.Changes[0].Verified {
		t.Fatalf("verify = %#v %v", state, err)
	}
	state, err = service.CultivationApply(t.Context(), alice, "apply", CultivationApplyRequest{EmployeeID: "emp", ExpectedRevision: state.Revision, ExpectedEmployeeRevision: 1, ExecutionScope: scope})
	if err != nil || state.Revision != 4 || state.BaseEmployeeRevision != 2 || len(state.Changes) != 0 {
		t.Fatalf("apply = %#v %v", state, err)
	}
	updated := store.rows["emp"]
	want := "employee-emp-" + change.ID
	if updated.Configuration.Instructions != "old instructions" || len(updated.Configuration.Capabilities) != 1 || updated.Configuration.Capabilities[0].Name != want {
		t.Fatalf("applied configuration = %#v", updated.Configuration)
	}
}

func TestCultivationProposeUpdatesBoundSkillReferenceInPlace(t *testing.T) {
	bound := skillReference("review", "1.0.0", "sha256:review")
	store := newMemoryEmployeeStore(testEmployee("alice", "ws"))
	store.rows["emp"].Configuration.Capabilities = []CapabilityRef{bound}
	service, _ := newCultivationService(store)
	service.skillResolver = fixedSkillResolver{available: true}
	alice, scope := iamPrincipal("alice", "ws"), ExecutionScope{WorkspaceID: "ws"}
	updated := skillReference("review", "1.1.0", "sha256:review-v2")
	state, err := service.CultivationPropose(t.Context(), alice, "propose", CultivationProposeRequest{
		EmployeeID: "emp", ExpectedEmployeeRevision: 1, ExecutionScope: scope,
		Changes: []CultivationProposal{{Target: CultivationTargetSkill, Skill: &updated}},
	})
	if err != nil {
		t.Fatal(err)
	}
	state, err = service.CultivationVerify(t.Context(), alice, "verify", CultivationVerifyRequest{EmployeeID: "emp", ExpectedRevision: state.Revision, ExecutionScope: scope})
	if err != nil || !state.Changes[0].Verified {
		t.Fatalf("verify = %#v %v", state, err)
	}
	if _, err = service.CultivationApply(t.Context(), alice, "apply", CultivationApplyRequest{EmployeeID: "emp", ExpectedRevision: state.Revision, ExpectedEmployeeRevision: 1, ExecutionScope: scope}); err != nil {
		t.Fatal(err)
	}
	capabilities := store.rows["emp"].Configuration.Capabilities
	if len(capabilities) != 1 || capabilities[0].Version != "1.1.0" || capabilities[0].Digest != "sha256:review-v2" {
		t.Fatalf("updated capability = %#v", capabilities)
	}
}

func TestCultivationVerifyReportsDeterministicReasons(t *testing.T) {
	store := newMemoryEmployeeStore(testEmployee("alice", "ws"))
	service, _ := newCultivationService(store)
	alice, scope := iamPrincipal("alice", "ws"), ExecutionScope{WorkspaceID: "ws"}
	off := false
	state, err := service.CultivationPropose(t.Context(), alice, "propose", CultivationProposeRequest{
		EmployeeID: "emp", ExpectedEmployeeRevision: 1, ExecutionScope: scope,
		Changes: []CultivationProposal{
			{Target: CultivationTargetRole, Title: "相同内容", After: "old instructions"},
			{Target: CultivationTargetSkill, SkillID: "missing-binding", After: "技能正文"},
			{Target: CultivationTargetRole, Title: "围栏", After: "```go\ncode"},
			{Target: CultivationTargetRole, Title: "不采用", After: "selected off", Selected: &off},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	state, err = service.CultivationVerify(t.Context(), alice, "verify", CultivationVerifyRequest{EmployeeID: "emp", ExpectedRevision: state.Revision, ExecutionScope: scope})
	if err != nil || len(state.Changes) != 4 {
		t.Fatalf("verify = %#v %v", state, err)
	}
	if state.Changes[0].Verified || !containsReason(state.Changes[0].ValidationErrors, "content_unchanged") {
		t.Fatalf("unchanged role = %#v", state.Changes[0])
	}
	if state.Changes[1].Verified || !containsReason(state.Changes[1].ValidationErrors, "skill_unavailable") {
		t.Fatalf("unbound skill = %#v", state.Changes[1])
	}
	if state.Changes[2].Verified || !containsReason(state.Changes[2].ValidationErrors, "markdown_fence_unclosed") {
		t.Fatalf("unclosed fence = %#v", state.Changes[2])
	}
	if state.Changes[3].Selected || state.Changes[3].Verified || len(state.Changes[3].ValidationErrors) != 0 {
		t.Fatalf("deselected proposal = %#v", state.Changes[3])
	}

	edited, err := service.CultivationEdit(t.Context(), alice, "edit", CultivationEditRequest{
		EmployeeID: "emp", ExpectedRevision: state.Revision, ExecutionScope: scope,
		Changes: []CultivationChange{{ID: state.Changes[0].ID, Title: strings.Repeat("t", 121), After: "old instructions", Selected: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	state, err = service.CultivationVerify(t.Context(), alice, "verify-again", CultivationVerifyRequest{EmployeeID: "emp", ExpectedRevision: edited.Revision, ExecutionScope: scope})
	if err != nil || !containsReason(state.Changes[0].ValidationErrors, "title_invalid") {
		t.Fatalf("long title = %#v %v", state.Changes[0], err)
	}
}

func TestCultivationVerifyRejectsMovedEmployeeBaseline(t *testing.T) {
	store := newMemoryEmployeeStore(testEmployee("alice", "ws"))
	service, cultivation := newCultivationService(store)
	alice, scope := iamPrincipal("alice", "ws"), ExecutionScope{WorkspaceID: "ws"}
	state, err := service.CultivationPropose(t.Context(), alice, "propose", CultivationProposeRequest{
		EmployeeID: "emp", ExpectedEmployeeRevision: 1, ExecutionScope: scope,
		Changes: []CultivationProposal{{Target: CultivationTargetRole, Title: "变更", After: "new instructions"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	state, err = service.CultivationVerify(t.Context(), alice, "verify", CultivationVerifyRequest{EmployeeID: "emp", ExpectedRevision: state.Revision, ExecutionScope: scope})
	if err != nil || !state.Changes[0].Verified {
		t.Fatalf("verify = %#v %v", state, err)
	}
	if _, err = service.Save(t.Context(), alice, "external-save", SaveRequest{
		EmployeeID: "emp", ExpectedRevision: 1, DisplayName: "员工",
		Configuration: Configuration{Instructions: "external instructions", Capabilities: []CapabilityRef{}}, ExecutionScope: scope,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = service.CultivationVerify(t.Context(), alice, "verify-moved", CultivationVerifyRequest{EmployeeID: "emp", ExpectedRevision: state.Revision, ExecutionScope: scope}); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("moved baseline = %v", err)
	}
	if cultivation.rows["emp"].Revision != state.Revision || store.rows["emp"].Configuration.Instructions != "external instructions" {
		t.Fatal("rejected verification changed state")
	}
}

func TestCultivationProposeRejectsInvalidSuggestions(t *testing.T) {
	store := newMemoryEmployeeStore(testEmployee("alice", "ws"))
	service, cultivation := newCultivationService(store)
	alice, scope := iamPrincipal("alice", "ws"), ExecutionScope{WorkspaceID: "ws"}
	ref := skillReference("cite", "1.0.0", "sha256:cite")
	latest, noDigest, wrongKind, noName := ref, ref, ref, ref
	latest.Version, noDigest.Digest, wrongKind.Kind, noName.Name = "latest", "", "mcp", ""
	tooMany := make([]CultivationProposal, cultivationMaxProposals+1)
	for i := range tooMany {
		tooMany[i] = CultivationProposal{Target: CultivationTargetRole, After: "正文"}
	}
	cases := []struct {
		name    string
		key     string
		changes []CultivationProposal
	}{
		{"no changes", "no-changes", nil},
		{"too many changes", "too-many", tooMany},
		{"blank key", " ", []CultivationProposal{{Target: CultivationTargetRole, After: "正文"}}},
		{"unknown target", "target", []CultivationProposal{{Target: "mcp", After: "正文"}}},
		{"role with skill", "role-skill", []CultivationProposal{{Target: CultivationTargetRole, Skill: &ref, After: "正文"}}},
		{"role removal", "role-remove", []CultivationProposal{{Target: CultivationTargetRole, Remove: true, After: "正文"}}},
		{"role without body", "role-body", []CultivationProposal{{Target: CultivationTargetRole}}},
		{"long title", "long-title", []CultivationProposal{{Target: CultivationTargetRole, Title: strings.Repeat("t", 121), After: "正文"}}},
		{"skill without body", "skill-empty", []CultivationProposal{{Target: CultivationTargetSkill}}},
		{"skill removal without ref", "skill-remove", []CultivationProposal{{Target: CultivationTargetSkill, Remove: true}}},
		{"skill ref with body", "skill-body", []CultivationProposal{{Target: CultivationTargetSkill, Skill: &ref, After: "正文"}}},
		{"skill ref with id", "skill-id", []CultivationProposal{{Target: CultivationTargetSkill, Skill: &ref, SkillID: "cite"}}},
		{"latest version", "latest", []CultivationProposal{{Target: CultivationTargetSkill, Skill: &latest}}},
		{"missing digest", "digest", []CultivationProposal{{Target: CultivationTargetSkill, Skill: &noDigest}}},
		{"wrong ref kind", "kind", []CultivationProposal{{Target: CultivationTargetSkill, Skill: &wrongKind}}},
		{"missing ref name", "name", []CultivationProposal{{Target: CultivationTargetSkill, Skill: &noName}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := service.CultivationPropose(t.Context(), alice, c.key, CultivationProposeRequest{EmployeeID: "emp", ExpectedEmployeeRevision: 1, ExecutionScope: scope, Changes: c.changes}); !errors.Is(err, ErrInvalid) {
				t.Fatalf("propose error = %v", err)
			}
			if len(cultivation.rows) != 0 || len(cultivation.receipts) != 0 || store.rows["emp"].Revision != 1 {
				t.Fatal("rejected proposal wrote state")
			}
		})
	}
}

func TestCultivationProposeDerivesTitlesSelectionAndDeduplicates(t *testing.T) {
	store := newMemoryEmployeeStore(testEmployee("alice", "ws"))
	service, _ := newCultivationService(store)
	alice, scope := iamPrincipal("alice", "ws"), ExecutionScope{WorkspaceID: "ws"}
	off := false
	long := skillReference(strings.Repeat("s", 200), "1.0.0", "sha256:long")
	state, err := service.CultivationPropose(t.Context(), alice, "propose", CultivationProposeRequest{
		EmployeeID: "emp", ExpectedEmployeeRevision: 1, ExecutionScope: scope,
		Changes: []CultivationProposal{
			{Target: CultivationTargetRole, After: "new instructions"},
			{Target: CultivationTargetSkill, After: "sop body"},
			{Target: CultivationTargetSkill, Skill: &long},
			{Target: CultivationTargetRole, Title: "重复", After: "duplicate body"},
			{Target: CultivationTargetRole, Title: "重复", After: "duplicate body"},
			{Target: CultivationTargetRole, Title: "不采用", After: "hidden", Selected: &off},
		},
	})
	if err != nil || len(state.Changes) != 5 {
		t.Fatalf("propose = %#v %v", state, err)
	}
	if state.Changes[0].Title != "角色 Prompt 调整" || state.Changes[1].Title != "Skill 内容调整" {
		t.Fatalf("default titles = %q %q", state.Changes[0].Title, state.Changes[1].Title)
	}
	if title := state.Changes[2].Title; !strings.HasPrefix(title, "引入 Skill ") || len([]rune(title)) != 120 {
		t.Fatalf("long skill title = %q", title)
	}
	if state.Changes[3].Title != "重复" || state.Changes[4].Selected {
		t.Fatalf("merged change = %#v selected=%#v", state.Changes[3], state.Changes[4])
	}
	sanitized, err := sanitizeCultivationProposals([]CultivationProposal{
		{Target: CultivationTargetRole, Title: "重复", After: "duplicate body"},
		{Target: CultivationTargetRole, Title: "重复", After: "duplicate body"},
	}, *store.rows["emp"].Configuration)
	if err != nil || len(sanitized) != 2 || sanitized[0].ID == sanitized[1].ID || !strings.HasSuffix(sanitized[1].ID, "-1") {
		t.Fatalf("duplicate sanitization = %#v %v", sanitized, err)
	}
	if store.rows["emp"].Revision != 1 || store.rows["emp"].Configuration.Instructions != "old instructions" {
		t.Fatal("proposal changed employee configuration")
	}
}

func TestCultivationApplyWithoutSkillPublisherFailsBeforeWriting(t *testing.T) {
	store := newMemoryEmployeeStore(testEmployee("alice", "ws"))
	cultivation := newMemoryCultivationStore()
	planner := &countingPlanner{changes: []CultivationChange{{Target: CultivationTargetSkill, Title: "新增 SOP", After: "按步骤核对来源"}}}
	service := New(Config{Store: store, Cultivation: cultivation, Planner: planner})
	alice, scope := iamPrincipal("alice", "ws"), ExecutionScope{WorkspaceID: "ws"}
	if _, err := service.CultivationSave(t.Context(), alice, "save", CultivationSaveRequest{EmployeeID: "emp", Guidance: "补充 SOP", ExecutionScope: scope}); err != nil {
		t.Fatal(err)
	}
	state, err := service.CultivationPrepare(t.Context(), alice, "prepare", CultivationPrepareRequest{EmployeeID: "emp", ExpectedRevision: 1, ExpectedEmployeeRevision: 1, ExecutionScope: scope})
	if err != nil {
		t.Fatal(err)
	}
	state, err = service.CultivationVerify(t.Context(), alice, "verify", CultivationVerifyRequest{EmployeeID: "emp", ExpectedRevision: state.Revision, ExecutionScope: scope})
	if err != nil || !state.Changes[0].Verified {
		t.Fatalf("verify = %#v %v", state, err)
	}
	if _, err = service.CultivationApply(t.Context(), alice, "apply", CultivationApplyRequest{EmployeeID: "emp", ExpectedRevision: state.Revision, ExpectedEmployeeRevision: 1, ExecutionScope: scope}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("missing publisher = %v", err)
	}
	if store.rows["emp"].Revision != 1 || cultivation.rows["emp"].Revision != state.Revision || len(store.rows["emp"].Configuration.Capabilities) != 0 {
		t.Fatal("failed apply wrote state")
	}
}

type materialReaderFixture struct {
	results map[string]struct{ content, reason string }
	calls   int
}

func (f *materialReaderFixture) ReadCultivationMaterial(_ context.Context, _ iam.Principal, material CultivationMaterial, _ ExecutionScope) (string, string) {
	f.calls++
	result := f.results[material.ID]
	return result.content, result.reason
}

func TestCultivationMaterialsRefreshAndPreparationInput(t *testing.T) {
	store := newMemoryEmployeeStore(testEmployee("alice", "ws"))
	cultivation := newMemoryCultivationStore()
	planner := &countingPlanner{}
	reader := &materialReaderFixture{results: map[string]struct{ content, reason string }{
		"lark":    {content: "远端正文"},
		"unknown": {reason: "forbidden"},
		"empty":   {},
	}}
	service := New(Config{Store: store, Cultivation: cultivation, Planner: planner, Materials: reader})
	alice, scope := iamPrincipal("alice", "ws"), ExecutionScope{WorkspaceID: "ws"}
	materials := []CultivationMaterial{
		{ID: "md", Kind: CultivationMaterialMarkdown, Name: "本地", Content: "本地正文"},
		{ID: "lark", Kind: CultivationMaterialLark, Name: "飞书", URL: "https://example.feishu.cn/docx/x"},
		{ID: "unknown", Kind: CultivationMaterialKnowledge, Name: "知识库", KnowledgeBaseID: "kb", DocumentID: "doc"},
		{ID: "empty", Kind: CultivationMaterialLark, Name: "空资料", URL: "https://example.feishu.cn/docx/empty"},
	}
	if _, err := service.CultivationSave(t.Context(), alice, "save", CultivationSaveRequest{EmployeeID: "emp", Materials: materials, Guidance: "结合资料", ExecutionScope: scope}); err != nil {
		t.Fatal(err)
	}
	state, err := service.CultivationGet(t.Context(), alice, "emp", scope)
	if err != nil || len(state.Materials) != 4 || reader.calls != 3 {
		t.Fatalf("get = %#v calls=%d err=%v", state, reader.calls, err)
	}
	if !state.Materials[0].Available || state.Materials[0].Content != "本地正文" {
		t.Fatalf("markdown material = %#v", state.Materials[0])
	}
	if !state.Materials[1].Available || state.Materials[1].Content != "" {
		t.Fatalf("online material leaked or denied = %#v", state.Materials[1])
	}
	if state.Materials[2].Available || state.Materials[2].UnavailableReason != "forbidden" || state.Materials[3].UnavailableReason != "material_empty" {
		t.Fatalf("unavailable reasons = %#v %#v", state.Materials[2], state.Materials[3])
	}
	prepared, err := service.CultivationPrepare(t.Context(), alice, "prepare", CultivationPrepareRequest{EmployeeID: "emp", ExpectedRevision: state.Revision, ExpectedEmployeeRevision: 1, ExecutionScope: scope})
	if err != nil || planner.calls != 1 || prepared.Revision != state.Revision+1 {
		t.Fatalf("prepare = %#v calls=%d err=%v", prepared, planner.calls, err)
	}
	if len(planner.last.Materials) != 4 || planner.last.Materials[1].Content != "远端正文" || planner.last.Guidance != "结合资料" {
		t.Fatalf("planner input = %#v", planner.last)
	}
	withoutReader := New(Config{Store: store, Cultivation: cultivation, Planner: planner})
	state, err = withoutReader.CultivationGet(t.Context(), alice, "emp", scope)
	if err != nil || state.Materials[1].UnavailableReason != "material_reader_unavailable" || state.Materials[1].Content != "" {
		t.Fatalf("missing reader = %#v %v", state, err)
	}
}

func TestCultivationApplyRejectsDuplicateRoleAndEmptySelection(t *testing.T) {
	store := newMemoryEmployeeStore(testEmployee("alice", "ws"))
	service, cultivation := newCultivationService(store)
	alice, scope := iamPrincipal("alice", "ws"), ExecutionScope{WorkspaceID: "ws"}
	state, err := service.CultivationPropose(t.Context(), alice, "propose", CultivationProposeRequest{
		EmployeeID: "emp", ExpectedEmployeeRevision: 1, ExecutionScope: scope,
		Changes: []CultivationProposal{
			{Target: CultivationTargetRole, Title: "角色一", After: "first instructions"},
			{Target: CultivationTargetRole, Title: "角色二", After: "second instructions"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	state, err = service.CultivationVerify(t.Context(), alice, "verify", CultivationVerifyRequest{EmployeeID: "emp", ExpectedRevision: state.Revision, ExecutionScope: scope})
	if err != nil || !state.Changes[0].Verified || !state.Changes[1].Verified {
		t.Fatalf("verify = %#v %v", state, err)
	}
	if _, err = service.CultivationApply(t.Context(), alice, "apply", CultivationApplyRequest{EmployeeID: "emp", ExpectedRevision: state.Revision, ExpectedEmployeeRevision: 1, ExecutionScope: scope}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("duplicate role apply = %v", err)
	}
	if store.rows["emp"].Revision != 1 || cultivation.rows["emp"].Revision != state.Revision {
		t.Fatal("rejected apply changed state")
	}
	for i := range state.Changes {
		state.Changes[i].Selected = false
	}
	deselected, err := service.CultivationEdit(t.Context(), alice, "deselect", CultivationEditRequest{EmployeeID: "emp", ExpectedRevision: state.Revision, Changes: state.Changes, ExecutionScope: scope})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.CultivationApply(t.Context(), alice, "apply-empty", CultivationApplyRequest{EmployeeID: "emp", ExpectedRevision: deselected.Revision, ExpectedEmployeeRevision: 1, ExecutionScope: scope}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty selection apply = %v", err)
	}
}
