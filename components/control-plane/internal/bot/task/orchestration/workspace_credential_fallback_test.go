package remotetask

import (
	"errors"
	"testing"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestCreateAndResolveTaskFallsBackToWorkspaceCredential(t *testing.T) {
	manager, repository, _, request := creationPolicyFixture(t)
	registry := credentialRegistryFixture(t)
	manager.resolveModel, manager.resolveGit = registry.ResolveForUser, testGitResolver
	request.ModelRef = taskcontract.ModelRef{GatewayID: "platform", Model: "deepseek-v4-flash"}
	request.IdempotencyKey = "workspace-fallback-create"

	// 无个人也无工作区凭据时拒绝创建。
	if _, err := manager.Create(t.Context(), request); err == nil {
		t.Fatal("expected creation rejection without any user/workspace credential")
	}

	wsAdmin := iam.WithPrincipal(t.Context(), iam.Principal{
		SubjectID: "ws-admin",
		Roles:     []iam.Role{iam.RoleWorkspaceAdmin},
		Memberships: []iam.Membership{
			{WorkspaceID: request.WorkspaceID, Role: iam.WorkspaceAdmin},
		},
	})
	if _, err := registry.SetWorkspace(wsAdmin, llmgateway.SetWorkspaceCredentialRequest{
		WorkspaceID: request.WorkspaceID, GatewayID: "platform", APIKey: "ws-task-secret",
	}); err != nil {
		t.Fatal(err)
	}

	taskID, err := manager.Create(t.Context(), request)
	if err != nil || taskID == "" || len(repository.records) != 1 {
		t.Fatalf("create with workspace fallback = %q, %v", taskID, err)
	}
	record := repository.records[taskID]
	resolved, err := manager.resolveRecordModel(iam.WithPrincipal(t.Context(), iam.Principal{
		SubjectID:    request.CreatedByUserID,
		WorkspaceIDs: []string{request.WorkspaceID},
	}), record)
	if err != nil || resolved.Secret != "ws-task-secret" || resolved.CredentialSource != llmgateway.CredentialSourceWorkspace {
		t.Fatalf("resolveRecordModel = %+v, %v", resolved, err)
	}
	selection := modelSelection(resolved)
	if selection.CredentialSource != string(llmgateway.CredentialSourceWorkspace) {
		t.Fatalf("modelSelection.CredentialSource = %q, want workspace", selection.CredentialSource)
	}

	// 若 Task 启动时按个人凭据冻结（CredentialSource 为空），个人凭据被删除后即使存在工作区共享凭据也不得静默切换来源。
	ownerCtx := iam.WithPrincipal(t.Context(), iam.Principal{
		SubjectID:    request.CreatedByUserID,
		WorkspaceIDs: []string{request.WorkspaceID},
	})
	frozenPersonal := record
	frozenPersonal.FrozenLifecycleSpec = &sandbox.SandboxSpec{}
	frozenPersonal.Model = ModelSelection{GatewayID: "platform", GatewayRevision: 1, CredentialRevision: 1, Profile: "deepseek-v4-flash"}
	if _, err := manager.resolveRecordModel(ownerCtx, frozenPersonal); !errors.Is(err, llmgateway.ErrSecretUnavailable) {
		t.Fatalf("frozen personal task silently switched to workspace credential: %v", err)
	}
}
