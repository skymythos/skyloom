package workspaceagent_test

import (
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	environment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestRunnerDispatchDigestsPreserveInputAndFrozenValues(t *testing.T) {
	input, err := workspaceagent.NormalizeDispatch(workspaceagent.ProjectThreadDispatchRequest{WorkspaceID: "workspace", ProjectID: "project", ParentConversationID: "main", WorkItemID: "work", OperationRevision: 1, Objective: "fix", AcceptanceCriteria: []string{"tests"}})
	if err != nil {
		t.Fatal(err)
	}
	frozen := input
	frozen.RuntimeID = "codex"
	frozen.ModelRef = &api.ThreadModelRef{GatewayID: "gateway", Model: "model"}
	frozen.Repositories = []string{"repo"}
	var wireInput, wireFrozen api.ProjectDispatchRequest
	if workspaceagent.ConvertLocal(input, &wireInput) != nil || workspaceagent.ConvertLocal(frozen, &wireFrozen) != nil {
		t.Fatal("request conversion failed")
	}
	record := api.ProjectDispatchRecord{Input: wireInput, InputSHA256: workspaceagent.DispatchDigest(input), EnvironmentGeneration: 2, Operation: api.ProjectDispatchOperation{ProjectDispatchRequest: wireFrozen}}
	record.Operation.RequestSHA256 = workspaceagent.DispatchHashForTest([]any{workspaceagent.DispatchDigest(frozen), environment.RuntimeConstraint{}, "", record.EnvironmentGeneration})
	if !workspaceagent.ValidRunnerDispatchDigests(record) {
		t.Fatal("valid defaulted request rejected")
	}
	record.Operation.Objective = "different"
	if workspaceagent.ValidRunnerDispatchDigests(record) {
		t.Fatal("changed frozen objective accepted")
	}
	record.Operation.Objective = frozen.Objective
	record.Input.Objective = "different"
	if workspaceagent.ValidRunnerDispatchDigests(record) {
		t.Fatal("changed input accepted")
	}
}
