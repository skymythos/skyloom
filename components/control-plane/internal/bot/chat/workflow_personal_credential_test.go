package workspaceagent_test

import (
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

func TestCloudWorkflowDefaultRequiresOnlyPersonalKey(t *testing.T) {
	gateway, models, admin, user := credentialBoundaryModels(t)
	resolver := workspaceagent.NewWorkflowProposalToolsForTest(workspaceagent.TestWorkflowProposalTools{Config: workspaceagent.WorkflowProposalToolsConfig{DefaultModel: models.Personal().Lock}})
	principal, _ := identity.PrincipalFromContext(user)
	turn := workspaceagent.Turn{Model: workspaceagent.ModelLock{LocalMachineID: "machine-a", ProviderID: "local-cli", ModelID: "local-default", LogicalModel: "local-default"}}
	request := taskcontract.CreateRequest{ExecutionTarget: taskcontract.ExecutionTarget{Kind: taskcontract.ExecutionSandboxPool}}
	if err := resolver.ResolveWorkflowModelForTest(user, principal, turn, &request); !errors.Is(err, workspaceagent.ErrPersonalCredentialUnavailable) {
		t.Fatalf("platform key admitted a personal Workflow: %v", err)
	}
	if _, err := gateway.SetCurrent(user, llmgateway.SetCredentialRequest{GatewayID: "models", APIKey: "personal-only"}); err != nil {
		t.Fatal(err)
	}
	if _, err := gateway.DeletePlatform(admin, llmgateway.DeletePlatformCredentialRequest{GatewayID: "models", ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	if err := resolver.ResolveWorkflowModelForTest(user, principal, turn, &request); err != nil || request.ModelRef.Model != "coding" || request.ModelRef.GatewayID != "models" {
		t.Fatalf("cloud Workflow required platform Key: %v request=%+v", err, request)
	}
}
