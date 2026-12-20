package employee

import (
	"context"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// 创建即有可雇佣的 Workspace 定义；培养保留个人改进，显式调整可见性时更新同一资产。
func TestCreateAuthoringEmployeeThenWorkspaceMemberCultivatesAndShares(t *testing.T) {
	store := newMemoryEmployeeStore()
	cultivation := newMemoryCultivationStore()
	syncCalls := 0
	service := New(Config{
		Store:       store,
		Cultivation: cultivation,
		SharePublisher: currentDefinitionPublisher{
			fixedSharePublisher: fixedSharePublisher{result: ShareResult{AssetID: "asset", ReleaseID: "release", Version: "1.0.0"}},
			save: func(context.Context, iam.Principal, Instance) (ShareResult, error) {
				syncCalls++
				return ShareResult{AssetID: "asset", ReleaseID: "release", Version: "1.0.0"}, nil
			},
		},
	})
	bob := memberPrincipal("bob")
	scope := ExecutionScope{WorkspaceID: "ws"}
	created, err := service.Save(t.Context(), bob, "create", SaveRequest{
		DisplayName: "创作员工", ExpectedRevision: 0, ExecutionScope: scope,
		Configuration: Configuration{Instructions: "初版职责说明", Capabilities: []CapabilityRef{}},
	})
	if err != nil || created.EmployeeID == "" || created.Revision != 1 || created.AuthoringWorkspaceID != "ws" || created.ShareAssetID != "asset" || created.ReadOnly || !created.CanTrain {
		t.Fatalf("created authoring employee = %#v %v", created, err)
	}

	carol := memberPrincipal("carol")
	state, err := service.CultivationPropose(t.Context(), carol, "propose", CultivationProposeRequest{
		EmployeeID: created.EmployeeID, ExpectedRevision: 0, ExpectedEmployeeRevision: created.Revision, ExecutionScope: scope,
		Changes: []CultivationProposal{{Target: CultivationTargetRole, After: "按成员约定核对来源后再交付"}},
	})
	if err != nil || state.Revision != 1 || len(state.Changes) != 1 {
		t.Fatalf("member propose = %#v %v", state, err)
	}
	state, err = service.CultivationVerify(t.Context(), carol, "verify", CultivationVerifyRequest{EmployeeID: created.EmployeeID, ExpectedRevision: state.Revision, ExecutionScope: scope})
	if err != nil || !state.Changes[0].Verified {
		t.Fatalf("member verify = %#v %v", state, err)
	}
	apply := CultivationApplyRequest{EmployeeID: created.EmployeeID, ExpectedRevision: state.Revision, ExpectedEmployeeRevision: created.Revision, ExecutionScope: scope}
	state, err = service.CultivationApply(t.Context(), carol, "apply", apply)
	if err != nil || state.BaseEmployeeRevision != 2 || syncCalls != 1 {
		t.Fatalf("member apply = %#v %v", state, err)
	}
	updated, err := store.Get(t.Context(), "bob", created.EmployeeID)
	if err != nil || updated.Revision != 2 || updated.Configuration.Instructions != "按成员约定核对来源后再交付" || updated.LastEditorUserID != "carol" {
		t.Fatalf("cultivated employee = %#v %v", updated, err)
	}

	shared, err := service.Share(t.Context(), carol, "share", ShareRequest{EmployeeID: created.EmployeeID, ExpectedRevision: 2, Scope: "public", ExecutionScope: scope})
	if err != nil || shared.AssetID != "asset" {
		t.Fatalf("explicit share = %#v %v", shared, err)
	}
	if updated := store.rows[created.EmployeeID]; updated.ShareAssetID != "asset" || updated.ShareEmployeeRevision != 2 || updated.LastEditorUserID != "carol" {
		t.Fatalf("share pointer = %#v", updated)
	}
}
