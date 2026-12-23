package employee

import (
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"

	"github.com/jackc/pgx/v5/pgxpool"
)

// 培养建议引用必须真实持久化到培养草稿，并在校验与应用后更新员工配置；
// 重复命令即使草稿已推进也复用原回执，不重复追加。
func TestPostgresCultivationProposePersistsSkillChangesAndApply(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	for _, schema := range []string{SchemaSQL, CultivationSchemaSQL} {
		if _, err = pool.Exec(t.Context(), schema); err != nil {
			t.Fatal(err)
		}
	}
	bound := skillReference("review", "1.0.0", "sha256:review")
	added := skillReference("cite", "1.0.0", "sha256:cite")
	store := NewPostgresStore(pool)
	service := New(Config{Store: store, Cultivation: NewCultivationPostgresStore(pool), SkillResolver: fixedSkillResolver{available: true}})
	alice := iam.Principal{SubjectID: "alice", Memberships: []iam.Membership{{UserID: "alice", WorkspaceID: "ws", Role: iam.WorkspaceMember}}}
	scope := ExecutionScope{WorkspaceID: "ws"}
	created, err := service.Save(t.Context(), alice, "create", SaveRequest{DisplayName: "员工", Configuration: Configuration{Instructions: "old instructions", Capabilities: []CapabilityRef{bound}}, ExecutionScope: scope})
	if err != nil {
		t.Fatal(err)
	}
	request := CultivationProposeRequest{
		EmployeeID: created.EmployeeID, ExpectedRevision: 0, ExpectedEmployeeRevision: created.Revision, ExecutionScope: scope,
		Changes: []CultivationProposal{
			{Target: CultivationTargetRole, After: "new instructions"},
			{Target: CultivationTargetSkill, Skill: &added},
			{Target: CultivationTargetSkill, Skill: &bound, Remove: true},
		},
	}
	state, err := service.CultivationPropose(t.Context(), alice, "propose", request)
	if err != nil || state.Revision != 1 || state.BaseEmployeeRevision != created.Revision || len(state.Changes) != 3 {
		t.Fatalf("propose = %#v %v", state, err)
	}
	reloaded, err := service.CultivationGet(t.Context(), alice, created.EmployeeID, scope)
	if err != nil || len(reloaded.Changes) != 3 || reloaded.Changes[1].Skill == nil || reloaded.Changes[1].Skill.Name != "cite" || !reloaded.Changes[2].Remove {
		t.Fatalf("reloaded draft = %#v %v", reloaded, err)
	}

	verified, err := service.CultivationVerify(t.Context(), alice, "verify", CultivationVerifyRequest{EmployeeID: created.EmployeeID, ExpectedRevision: 1, ExecutionScope: scope})
	if err != nil || verified.Revision != 2 {
		t.Fatalf("verify = %#v %v", verified, err)
	}
	for _, change := range verified.Changes {
		if !change.Verified {
			t.Fatalf("unverified = %#v", change)
		}
	}
	applied, err := service.CultivationApply(t.Context(), alice, "apply", CultivationApplyRequest{EmployeeID: created.EmployeeID, ExpectedRevision: 2, ExpectedEmployeeRevision: created.Revision, ExecutionScope: scope})
	if err != nil || applied.Revision != 3 || len(applied.Changes) != 0 || applied.BaseEmployeeRevision != 2 {
		t.Fatalf("apply = %#v %v", applied, err)
	}
	updated, err := store.Get(t.Context(), "alice", created.EmployeeID)
	if err != nil || updated.Configuration.Instructions != "new instructions" || len(updated.Configuration.Capabilities) != 1 || updated.Configuration.Capabilities[0].Name != "cite" {
		t.Fatalf("updated employee = %#v %v", updated, err)
	}
	replayed, err := service.CultivationPropose(t.Context(), alice, "propose", request)
	if err != nil || replayed.Revision != 1 || len(replayed.Changes) != 3 {
		t.Fatalf("replay = %#v %v", replayed, err)
	}
}
