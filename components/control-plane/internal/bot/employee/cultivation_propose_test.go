package employee

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type fixedSkillResolver struct {
	available bool
	err       error
}

func (r fixedSkillResolver) ResolveCultivationSkill(context.Context, iam.Principal, ExecutionScope, CapabilityRef) (bool, error) {
	return r.available, r.err
}

func skillReference(name, version, digest string) CapabilityRef {
	return CapabilityRef{AssetID: "asset-" + name, Kind: "skill", Name: name, Version: version, Digest: digest}
}

func TestCultivationProposeAddsAndRemovesSkillReferenceThroughVerifyAndApply(t *testing.T) {
	bound := skillReference("review", "1.0.0", "sha256:review")
	added := skillReference("cite", "1.0.0", "sha256:cite")
	store := newMemoryEmployeeStore(testEmployee("alice", "ws"))
	store.rows["emp"].Configuration.Capabilities = []CapabilityRef{bound}
	service, _ := newCultivationService(store)
	service.skillResolver = fixedSkillResolver{available: true}
	alice := iam.Principal{SubjectID: "alice", Memberships: []iam.Membership{{UserID: "alice", WorkspaceID: "ws", Role: iam.WorkspaceMember}}}
	scope := ExecutionScope{WorkspaceID: "ws"}

	state, err := service.CultivationPropose(t.Context(), alice, "propose", CultivationProposeRequest{
		EmployeeID: "emp", ExpectedRevision: 0, ExpectedEmployeeRevision: 1, ExecutionScope: scope,
		Changes: []CultivationProposal{
			{Target: CultivationTargetRole, After: "new instructions"},
			{Target: CultivationTargetSkill, Skill: &added},
			{Target: CultivationTargetSkill, Skill: &bound, Remove: true},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if state.Revision != 1 || state.BaseEmployeeRevision != 1 || len(state.Changes) != 3 {
		t.Fatalf("propose state = %#v", state)
	}
	for _, change := range state.Changes {
		if !strings.HasPrefix(change.ID, "chg_") || !change.Selected || change.Verified {
			t.Fatalf("proposal = %#v", change)
		}
	}
	if state.Changes[0].Before != "old instructions" || state.Changes[0].Title != "角色 Prompt 调整" {
		t.Fatalf("role proposal = %#v", state.Changes[0])
	}
	if state.Changes[1].After != "引入 Skill cite@1.0.0" || state.Changes[1].Skill == nil || state.Changes[1].Remove {
		t.Fatalf("add proposal = %#v", state.Changes[1])
	}
	if !state.Changes[2].Remove || state.Changes[2].After != "取消 Skill 引用 review@1.0.0" {
		t.Fatalf("remove proposal = %#v", state.Changes[2])
	}

	state, err = service.CultivationVerify(t.Context(), alice, "verify", CultivationVerifyRequest{EmployeeID: "emp", ExpectedRevision: 1, ExecutionScope: scope})
	if err != nil || state.Revision != 2 {
		t.Fatalf("verify = %#v %v", state, err)
	}
	for _, change := range state.Changes {
		if !change.Verified || len(change.ValidationErrors) != 0 {
			t.Fatalf("verified change = %#v", change)
		}
	}
	state, err = service.CultivationApply(t.Context(), alice, "apply", CultivationApplyRequest{EmployeeID: "emp", ExpectedRevision: 2, ExpectedEmployeeRevision: 1, ExecutionScope: scope})
	if err != nil || state.Revision != 3 || len(state.Changes) != 0 || state.BaseEmployeeRevision != 2 {
		t.Fatalf("apply = %#v %v", state, err)
	}
	updated := store.rows["emp"]
	if updated.Configuration.Instructions != "new instructions" || len(updated.Configuration.Capabilities) != 1 || updated.Configuration.Capabilities[0].Name != "cite" {
		t.Fatalf("applied configuration = %#v", updated.Configuration)
	}
}

func TestCultivationApplyRejectsSkillWithdrawnAfterVerification(t *testing.T) {
	for _, failure := range []fixedSkillResolver{{available: false}, {err: errors.New("registry unavailable")}} {
		store := newMemoryEmployeeStore(testEmployee("alice", "ws"))
		service, cultivation := newCultivationService(store)
		service.skillResolver = fixedSkillResolver{available: true}
		alice := memberPrincipal("alice")
		scope := ExecutionScope{WorkspaceID: "ws"}
		ref := skillReference("cite", "1.0.0", "sha256:cite")
		state, err := service.CultivationPropose(t.Context(), alice, "propose", CultivationProposeRequest{
			EmployeeID: "emp", ExpectedEmployeeRevision: 1, ExecutionScope: scope,
			Changes: []CultivationProposal{{Target: CultivationTargetSkill, Skill: &ref}},
		})
		if err != nil {
			t.Fatal(err)
		}
		state, err = service.CultivationVerify(t.Context(), alice, "verify", CultivationVerifyRequest{EmployeeID: "emp", ExpectedRevision: state.Revision, ExecutionScope: scope})
		if err != nil || !state.Changes[0].Verified {
			t.Fatalf("verify = %#v %v", state, err)
		}
		service.skillResolver = failure
		_, err = service.CultivationApply(t.Context(), alice, "apply", CultivationApplyRequest{EmployeeID: "emp", ExpectedRevision: state.Revision, ExpectedEmployeeRevision: 1, ExecutionScope: scope})
		if !errors.Is(err, ErrNotReady) {
			t.Fatalf("apply after dependency changed = %v", err)
		}
		if store.rows["emp"].Revision != 1 || len(store.rows["emp"].Configuration.Capabilities) != 0 || cultivation.rows["emp"].Revision != state.Revision {
			t.Fatal("failed apply changed the employee or cultivation")
		}
	}
}

func TestCultivationProposeRejectsStaleRevisionAndReportsDependencyFailures(t *testing.T) {
	bound := skillReference("review", "1.0.0", "sha256:review")
	added := skillReference("cite", "1.0.0", "sha256:cite")
	store := newMemoryEmployeeStore(testEmployee("alice", "ws"))
	store.rows["emp"].Configuration.Capabilities = []CapabilityRef{bound}
	service, _ := newCultivationService(store)
	alice := iam.Principal{SubjectID: "alice", Memberships: []iam.Membership{{UserID: "alice", WorkspaceID: "ws", Role: iam.WorkspaceMember}}}
	scope := ExecutionScope{WorkspaceID: "ws"}
	revision := uint64(0)
	propose := func(changes ...CultivationProposal) (Cultivation, error) {
		key := "propose-" + strconv.FormatUint(revision, 10)
		state, err := service.CultivationPropose(t.Context(), alice, key, CultivationProposeRequest{EmployeeID: "emp", ExpectedRevision: revision, ExpectedEmployeeRevision: 1, ExecutionScope: scope, Changes: changes})
		if err == nil {
			revision = state.Revision
		}
		return state, err
	}
	verify := func() (Cultivation, error) {
		key := "verify-" + strconv.FormatUint(revision, 10)
		state, err := service.CultivationVerify(t.Context(), alice, key, CultivationVerifyRequest{EmployeeID: "emp", ExpectedRevision: revision, ExecutionScope: scope})
		if err == nil {
			revision = state.Revision
		}
		return state, err
	}
	if _, err := service.CultivationPropose(t.Context(), alice, "stale", CultivationProposeRequest{EmployeeID: "emp", ExpectedRevision: 5, ExpectedEmployeeRevision: 1, ExecutionScope: scope, Changes: []CultivationProposal{{Target: CultivationTargetRole, After: "x"}}}); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale draft = %v", err)
	}
	if _, err := service.CultivationPropose(t.Context(), alice, "stale-employee", CultivationProposeRequest{EmployeeID: "emp", ExpectedRevision: 0, ExpectedEmployeeRevision: 9, ExecutionScope: scope, Changes: []CultivationProposal{{Target: CultivationTargetRole, After: "x"}}}); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale employee = %v", err)
	}

	if _, err := propose(CultivationProposal{Target: CultivationTargetSkill, Skill: &added}); err != nil {
		t.Fatal(err)
	}
	state, err := verify()
	if err != nil || state.Changes[0].Verified || !containsReason(state.Changes[0].ValidationErrors, "skill_dependency_unavailable") {
		t.Fatalf("missing resolver = %#v %v", state.Changes[0], err)
	}

	service.skillResolver = fixedSkillResolver{available: false}
	if _, err = propose(CultivationProposal{Target: CultivationTargetSkill, Skill: &added}); err != nil {
		t.Fatal(err)
	}
	state, err = verify()
	if err != nil || state.Changes[0].Verified || !containsReason(state.Changes[0].ValidationErrors, "skill_unavailable") {
		t.Fatalf("unavailable reference = %#v %v", state.Changes[0], err)
	}

	unbound := skillReference("missing", "1.0.0", "sha256:missing")
	if _, err = propose(CultivationProposal{Target: CultivationTargetSkill, Skill: &unbound, Remove: true}); err != nil {
		t.Fatal(err)
	}
	state, err = verify()
	removal := state.Changes[len(state.Changes)-1]
	if err != nil || removal.Verified || !containsReason(removal.ValidationErrors, "skill_unavailable") {
		t.Fatalf("unbound removal = %#v %v", removal, err)
	}
}

func TestCultivationProposeIsIdempotentAndDoesNotOverwriteEditedSuggestions(t *testing.T) {
	store := newMemoryEmployeeStore(testEmployee("alice", "ws"))
	service, _ := newCultivationService(store)
	alice := iam.Principal{SubjectID: "alice", Memberships: []iam.Membership{{UserID: "alice", WorkspaceID: "ws", Role: iam.WorkspaceMember}}}
	scope := ExecutionScope{WorkspaceID: "ws"}
	request := CultivationProposeRequest{
		EmployeeID: "emp", ExpectedRevision: 0, ExpectedEmployeeRevision: 1, ExecutionScope: scope,
		Changes: []CultivationProposal{{Target: CultivationTargetRole, Title: "核对出处", After: "先核对出处"}},
	}
	first, err := service.CultivationPropose(t.Context(), alice, "propose", request)
	if err != nil || first.Revision != 1 || len(first.Changes) != 1 {
		t.Fatalf("first = %#v %v", first, err)
	}
	replay, err := service.CultivationPropose(t.Context(), alice, "propose", request)
	if err != nil || replay.Revision != 1 || len(replay.Changes) != 1 {
		t.Fatalf("replay = %#v %v", replay, err)
	}
	state, err := service.CultivationEdit(t.Context(), alice, "edit", CultivationEditRequest{EmployeeID: "emp", ExpectedRevision: 1, Changes: []CultivationChange{{ID: first.Changes[0].ID, Title: "核对出处", After: "用户改写", Selected: true}}, ExecutionScope: scope})
	if err != nil || state.Changes[0].After != "用户改写" {
		t.Fatalf("edit = %#v %v", state, err)
	}
	request.ExpectedRevision = 2
	again, err := service.CultivationPropose(t.Context(), alice, "propose-again", request)
	if err != nil || again.Revision != 3 || len(again.Changes) != 1 || again.Changes[0].After != "用户改写" {
		t.Fatalf("repeat = %#v %v", again, err)
	}
}

func TestCultivationProposeRebasesStaleVerifiedSuggestionsAfterEmployeeChange(t *testing.T) {
	store := newMemoryEmployeeStore(testEmployee("alice", "ws"))
	service, _ := newCultivationService(store)
	alice := iam.Principal{SubjectID: "alice", Memberships: []iam.Membership{{UserID: "alice", WorkspaceID: "ws", Role: iam.WorkspaceMember}}}
	scope := ExecutionScope{WorkspaceID: "ws"}
	state, err := service.CultivationPropose(t.Context(), alice, "propose", CultivationProposeRequest{
		EmployeeID: "emp", ExpectedRevision: 0, ExpectedEmployeeRevision: 1, ExecutionScope: scope,
		Changes: []CultivationProposal{{Target: CultivationTargetRole, Title: "核对出处", After: "old instructions + 核对"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	state, err = service.CultivationVerify(t.Context(), alice, "verify", CultivationVerifyRequest{EmployeeID: "emp", ExpectedRevision: state.Revision, ExecutionScope: scope})
	if err != nil || !state.Changes[0].Verified {
		t.Fatalf("initial verify = %#v %v", state, err)
	}
	saved, err := service.Save(t.Context(), alice, "employee-save", SaveRequest{
		EmployeeID: "emp", ExpectedRevision: 1, DisplayName: "员工",
		Configuration: Configuration{Instructions: "external instructions", Capabilities: []CapabilityRef{}}, ExecutionScope: scope,
	})
	if err != nil || saved.Revision != 2 {
		t.Fatalf("external save = %#v %v", saved, err)
	}
	off := false
	state, err = service.CultivationPropose(t.Context(), alice, "propose-after-change", CultivationProposeRequest{
		EmployeeID: "emp", ExpectedRevision: state.Revision, ExpectedEmployeeRevision: saved.Revision, ExecutionScope: scope,
		Changes: []CultivationProposal{{Target: CultivationTargetRole, Title: "新建议", After: "another change", Selected: &off}},
	})
	if err != nil || state.BaseEmployeeRevision != saved.Revision {
		t.Fatalf("rebase = %#v %v", state, err)
	}
	old := state.Changes[0]
	if old.Verified || old.Before != "external instructions" || len(old.ValidationErrors) != 0 {
		t.Fatalf("stale suggestion not reset = %#v", old)
	}
	if _, err = service.CultivationApply(t.Context(), alice, "apply-before-reverify", CultivationApplyRequest{EmployeeID: "emp", ExpectedRevision: state.Revision, ExpectedEmployeeRevision: saved.Revision, ExecutionScope: scope}); !errors.Is(err, ErrNotReady) {
		t.Fatalf("apply with stale verification = %v", err)
	}
	state, err = service.CultivationVerify(t.Context(), alice, "verify-again", CultivationVerifyRequest{EmployeeID: "emp", ExpectedRevision: state.Revision, ExecutionScope: scope})
	if err != nil || !state.Changes[0].Verified {
		t.Fatalf("reverify = %#v %v", state, err)
	}
	state, err = service.CultivationApply(t.Context(), alice, "apply", CultivationApplyRequest{EmployeeID: "emp", ExpectedRevision: state.Revision, ExpectedEmployeeRevision: saved.Revision, ExecutionScope: scope})
	if err != nil || state.BaseEmployeeRevision != 3 || store.rows["emp"].Configuration.Instructions != "old instructions + 核对" || len(state.Changes) != 1 {
		t.Fatalf("apply after rebase = %#v %v", state, err)
	}
}

func TestCultivationApplyRebasesRemainingSuggestionsToNewEmployeeBase(t *testing.T) {
	store := newMemoryEmployeeStore(testEmployee("alice", "ws"))
	service, _ := newCultivationService(store)
	service.skillResolver = fixedSkillResolver{available: true}
	alice := iam.Principal{SubjectID: "alice", Memberships: []iam.Membership{{UserID: "alice", WorkspaceID: "ws", Role: iam.WorkspaceMember}}}
	scope := ExecutionScope{WorkspaceID: "ws"}
	added := skillReference("cite", "1.0.0", "sha256:cite")
	state, err := service.CultivationPropose(t.Context(), alice, "propose", CultivationProposeRequest{
		EmployeeID: "emp", ExpectedRevision: 0, ExpectedEmployeeRevision: 1, ExecutionScope: scope,
		Changes: []CultivationProposal{
			{Target: CultivationTargetRole, Title: "角色建议", After: "role change"},
			{Target: CultivationTargetSkill, Skill: &added},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	state, err = service.CultivationVerify(t.Context(), alice, "verify", CultivationVerifyRequest{EmployeeID: "emp", ExpectedRevision: state.Revision, ExecutionScope: scope})
	if err != nil || !state.Changes[0].Verified || !state.Changes[1].Verified {
		t.Fatalf("verify = %#v %v", state, err)
	}
	skillChange := state.Changes[1]
	state, err = service.CultivationEdit(t.Context(), alice, "deselect", CultivationEditRequest{EmployeeID: "emp", ExpectedRevision: state.Revision, Changes: []CultivationChange{{ID: skillChange.ID, Title: skillChange.Title, After: skillChange.After, Selected: false}}, ExecutionScope: scope})
	if err != nil || state.Changes[1].Selected || !state.Changes[1].Verified {
		t.Fatalf("deselect = %#v %v", state, err)
	}
	state, err = service.CultivationApply(t.Context(), alice, "apply", CultivationApplyRequest{EmployeeID: "emp", ExpectedRevision: state.Revision, ExpectedEmployeeRevision: 1, ExecutionScope: scope})
	if err != nil || len(state.Changes) != 1 || state.Changes[0].Verified || state.BaseEmployeeRevision != 2 {
		t.Fatalf("apply = %#v %v", state, err)
	}
	remaining := state.Changes[0]
	state, err = service.CultivationEdit(t.Context(), alice, "reselect", CultivationEditRequest{EmployeeID: "emp", ExpectedRevision: state.Revision, Changes: []CultivationChange{{ID: remaining.ID, Title: remaining.Title, After: remaining.After, Selected: true}}, ExecutionScope: scope})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.CultivationApply(t.Context(), alice, "apply-unverified", CultivationApplyRequest{EmployeeID: "emp", ExpectedRevision: state.Revision, ExpectedEmployeeRevision: 2, ExecutionScope: scope}); !errors.Is(err, ErrNotReady) {
		t.Fatalf("apply remaining unverified = %v", err)
	}
}

func containsReason(reasons []string, want string) bool {
	return slices.Contains(reasons, want)
}
