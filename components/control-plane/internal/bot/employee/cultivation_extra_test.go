package employee

import (
	"errors"
	"strconv"
	"testing"
)

func TestCultivationPrepareRequiresPlannerAndReadableMaterial(t *testing.T) {
	store := newMemoryEmployeeStore(testEmployee("alice", "ws"))
	alice, scope := iamPrincipal("alice", "ws"), ExecutionScope{WorkspaceID: "ws"}
	cultivation := newMemoryCultivationStore()
	if _, err := New(Config{Store: store, Cultivation: cultivation}).CultivationSave(t.Context(), alice, "save", CultivationSaveRequest{EmployeeID: "emp", Guidance: "补充边界", ExecutionScope: scope}); err != nil {
		t.Fatal(err)
	}
	if _, err := New(Config{Store: store, Cultivation: cultivation}).CultivationPrepare(t.Context(), alice, "prepare", CultivationPrepareRequest{EmployeeID: "emp", ExpectedRevision: 1, ExpectedEmployeeRevision: 1, ExecutionScope: scope}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("missing planner = %v", err)
	}

	planner := &countingPlanner{changes: []CultivationChange{{Target: CultivationTargetRole, Title: "材料建议", After: "new instructions"}}}
	service := New(Config{Store: store, Cultivation: cultivation, Planner: planner})
	materials := []CultivationMaterial{{ID: "md", Kind: CultivationMaterialMarkdown, Name: "资料", Content: "正文"}}
	if _, err := service.CultivationSave(t.Context(), alice, "material", CultivationSaveRequest{EmployeeID: "emp", ExpectedRevision: 1, Materials: materials, ExecutionScope: scope}); err != nil {
		t.Fatal(err)
	}
	state, err := service.CultivationPrepare(t.Context(), alice, "prepare-material", CultivationPrepareRequest{EmployeeID: "emp", ExpectedRevision: 2, ExpectedEmployeeRevision: 1, ExecutionScope: scope})
	if err != nil || planner.calls != 1 || len(planner.last.Materials) != 1 || !planner.last.Materials[0].Available || planner.last.Guidance != "" {
		t.Fatalf("prepare = %#v calls=%d input=%#v err=%v", state, planner.calls, planner.last, err)
	}
	loaded, err := service.CultivationGet(t.Context(), alice, "emp", scope)
	if err != nil || len(loaded.Changes) != 1 || loaded.Changes[0].Sources == nil {
		t.Fatalf("normalized draft = %#v %v", loaded, err)
	}
}

func TestCultivationPrepareKeepsOnlyBoundSkillIdentifiers(t *testing.T) {
	bound := skillReference("review", "1.0.0", "sha256:review")
	store := newMemoryEmployeeStore(testEmployee("alice", "ws"))
	store.rows["emp"].Configuration.Capabilities = []CapabilityRef{bound}
	planner := &countingPlanner{changes: []CultivationChange{
		{Target: CultivationTargetSkill, Title: "按名称", After: "正文一", SkillID: "review"},
		{Target: CultivationTargetSkill, Title: "按资产", After: "正文二", SkillID: "asset-review"},
		{Target: CultivationTargetSkill, Title: "未绑定", After: "正文三", SkillID: "missing"},
	}}
	service := New(Config{Store: store, Cultivation: newMemoryCultivationStore(), Planner: planner})
	alice, scope := iamPrincipal("alice", "ws"), ExecutionScope{WorkspaceID: "ws"}
	if _, err := service.CultivationSave(t.Context(), alice, "save", CultivationSaveRequest{EmployeeID: "emp", Guidance: "补充边界", ExecutionScope: scope}); err != nil {
		t.Fatal(err)
	}
	state, err := service.CultivationPrepare(t.Context(), alice, "prepare", CultivationPrepareRequest{EmployeeID: "emp", ExpectedRevision: 1, ExpectedEmployeeRevision: 1, ExecutionScope: scope})
	if err != nil || len(state.Changes) != 3 {
		t.Fatalf("prepare = %#v %v", state, err)
	}
	if state.Changes[0].SkillID != "review" || state.Changes[1].SkillID != "asset-review" || state.Changes[2].SkillID != "" {
		t.Fatalf("skill identifiers = %q %q %q", state.Changes[0].SkillID, state.Changes[1].SkillID, state.Changes[2].SkillID)
	}
}

func TestCultivationProposeRebasesBoundSkillRemoval(t *testing.T) {
	bound := skillReference("review", "1.0.0", "sha256:review")
	store := newMemoryEmployeeStore(testEmployee("alice", "ws"))
	store.rows["emp"].Configuration.Capabilities = []CapabilityRef{bound}
	service, _ := newCultivationService(store)
	service.skillResolver = fixedSkillResolver{available: true}
	alice, scope := iamPrincipal("alice", "ws"), ExecutionScope{WorkspaceID: "ws"}
	state, err := service.CultivationPropose(t.Context(), alice, "propose", CultivationProposeRequest{
		EmployeeID: "emp", ExpectedEmployeeRevision: 1, ExecutionScope: scope,
		Changes: []CultivationProposal{{Target: CultivationTargetSkill, Skill: &bound, Remove: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	state, err = service.CultivationVerify(t.Context(), alice, "verify", CultivationVerifyRequest{EmployeeID: "emp", ExpectedRevision: state.Revision, ExecutionScope: scope})
	if err != nil || !state.Changes[0].Verified {
		t.Fatalf("verify = %#v %v", state, err)
	}
	saved, err := service.Save(t.Context(), alice, "external", SaveRequest{
		EmployeeID: "emp", ExpectedRevision: 1, DisplayName: "员工",
		Configuration: Configuration{Instructions: "external instructions", Capabilities: []CapabilityRef{bound}}, ExecutionScope: scope,
	})
	if err != nil {
		t.Fatal(err)
	}
	state, err = service.CultivationPropose(t.Context(), alice, "propose-after-change", CultivationProposeRequest{
		EmployeeID: "emp", ExpectedRevision: state.Revision, ExpectedEmployeeRevision: saved.Revision, ExecutionScope: scope,
		Changes: []CultivationProposal{{Target: CultivationTargetRole, Title: "新建议", After: "another change"}},
	})
	if err != nil || len(state.Changes) != 2 {
		t.Fatalf("rebase = %#v %v", state, err)
	}
	removal := state.Changes[0]
	if removal.Before != "review@1.0.0" || removal.Verified || len(removal.ValidationErrors) != 0 {
		t.Fatalf("rebased removal = %#v", removal)
	}
}

func TestCultivationEditCapsToolReferences(t *testing.T) {
	store := newMemoryEmployeeStore(testEmployee("alice", "ws"))
	service, _ := newCultivationService(store)
	alice, scope := iamPrincipal("alice", "ws"), ExecutionScope{WorkspaceID: "ws"}
	state, err := service.CultivationPropose(t.Context(), alice, "propose", CultivationProposeRequest{
		EmployeeID: "emp", ExpectedEmployeeRevision: 1, ExecutionScope: scope,
		Changes: []CultivationProposal{{Target: CultivationTargetRole, After: "new instructions"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	tools := make([]string, 21)
	for i := range tools {
		tools[i] = "tool-" + strconv.Itoa(i)
	}
	edited, err := service.CultivationEdit(t.Context(), alice, "edit", CultivationEditRequest{
		EmployeeID: "emp", ExpectedRevision: state.Revision, ExecutionScope: scope,
		Changes: []CultivationChange{{ID: state.Changes[0].ID, After: "new instructions", Tools: tools, Selected: true}},
	})
	if err != nil || len(edited.Changes[0].Tools) != 20 || edited.Changes[0].Tools[19] != "tool-19" {
		t.Fatalf("capped tools = %#v %v", edited.Changes[0].Tools, err)
	}
}
