package remotetask

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/toolchain"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	modelpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/policy"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestOfficialTaskFreezesOneCredentialForPlanningAndWorkNode(t *testing.T) {
	m, repository, _, q := creationPolicyFixture(t)
	registry := credentialRegistryFixture(t)
	m.resolveModel, m.personalProviderModels, m.repository = registry.ResolveForUser, registry, repository
	ctx := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: q.CreatedByUserID, WorkspaceIDs: []string{q.WorkspaceID}})
	q.ModelRef = taskcontract.ModelRef{GatewayID: "personal-qwen", Model: "qwen-plus"}
	old, err := registry.SetPersonalModelKey(ctx, llmgateway.SetCredentialRequest{GatewayID: q.ModelRef.GatewayID, APIKey: "first-personal-key"})
	if err != nil {
		t.Fatal(err)
	}
	taskID, err := m.CreatePersonalProviderTask(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	record, err := repository.Get(ctx, taskID)
	if err != nil {
		t.Fatal(err)
	}
	if record.Model.CredentialRevision != old.Revision || record.Model.GatewayID != "personal-qwen" || record.Model.Profile != "qwen-plus" {
		t.Fatalf("incorrect frozen model: %+v", record.Model)
	}
	encoded, err := json.Marshal(record)
	if err != nil || strings.Contains(string(encoded), "first-personal-key") {
		t.Fatal("credential leaked into the stored task")
	}
	current, err := registry.SetPersonalModelKey(ctx, llmgateway.SetCredentialRequest{GatewayID: q.ModelRef.GatewayID, APIKey: "new-personal-key", ExpectedRevision: old.Revision})
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := m.resolveRecordModel(ctx, record)
	if err != nil || resolved.Secret != "first-personal-key" || resolved.BaseURL != "https://dashscope-intl.aliyuncs.com/compatible-mode/v1" || resolved.Protocol != runnerv1.ModelProtocolOpenAIChatCompletions {
		t.Fatalf("wrong restored model: protocol=%s url=%s err=%v", resolved.Protocol, resolved.BaseURL, err)
	}
	assertOfficialTaskDelivery(t, m, record, resolved)
	deleted, err := registry.DeletePersonalModelKey(ctx, llmgateway.DeleteCredentialRequest{GatewayID: q.ModelRef.GatewayID, ExpectedRevision: current.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.resolveRecordModel(ctx, record); !errors.Is(err, llmgateway.ErrSecretUnavailable) {
		t.Fatalf("old version recovered after deletion: %v", err)
	} else {
		assertCredentialRequirements(t, err, "llm")
	}
	if err := m.RetryCreation(ctx, q.WorkspaceID, taskID); !errors.Is(err, llmgateway.ErrSecretUnavailable) {
		t.Fatalf("requeued a task with revoked credentials: %v", err)
	}
	if _, err := registry.SetPersonalModelKey(ctx, llmgateway.SetCredentialRequest{GatewayID: q.ModelRef.GatewayID, APIKey: "reauthorized-key", ExpectedRevision: deleted.Revision}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.resolveRecordModel(ctx, record); !errors.Is(err, llmgateway.ErrSecretUnavailable) {
		t.Fatalf("reauthorization revived an old Task credential: %v", err)
	}
}

func assertOfficialTaskDelivery(t *testing.T, m *Manager, record persistedRecord, model llmgateway.ResolvedModel) {
	t.Helper()
	runtime, _, valid := modelExecutionRuntimes(model)
	if !valid || runtime.RuntimeID != "pi" {
		t.Fatalf("task runtime=%s", runtime.RuntimeID)
	}
	frozen, ok := FrozenPersonalProviderPlanningModel(taskPlanningContext(t.Context(), record.Request, model))
	if !ok || frozen.APIKey != model.Secret || frozen.BaseURL != model.BaseURL || string(frozen.Protocol) != string(model.Protocol) {
		t.Fatal("planner did not inherit the frozen official endpoint, key and protocol")
	}
	material, err := m.runtimeBootstrap(record.WorkspaceID, record.TaskID, "sandbox", 1, "token", model, gitconnector.ResolvedCredential{}, KnowledgeResolution{}, CapabilityResolution{}, toolchain.Lock{}, "task", record.TaskID, "")
	if err != nil || string(material.model[sandbox.RunnerModelAPIKeyEnv]) != model.Secret ||
		environmentValue(material.environment, "FUSION_TASK_BASE_URL") != model.BaseURL ||
		environmentValue(material.environment, "FUSION_TASK_MODEL_PROTOCOL") != string(model.Protocol) {
		t.Fatalf("bootstrap did not deliver the frozen official model: %v", err)
	}
}

func TestOfficialTaskAdmissionRejectsNonOwnersAndIndirectUse(t *testing.T) {
	m, repository, _, q := creationPolicyFixture(t)
	q.ModelRef = taskcontract.ModelRef{GatewayID: "personal-openai", Model: "gpt-5.4"}
	owner := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: q.CreatedByUserID, WorkspaceIDs: []string{q.WorkspaceID}})
	another := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "other", WorkspaceIDs: []string{q.WorkspaceID}})
	if _, err := m.Create(owner, q); !errors.Is(err, taskpolicy.ErrForbidden) {
		t.Fatalf("ordinary internal Create admitted official key: %v", err)
	}
	if _, err := m.CreatePersonalProviderTask(another, q); !errors.Is(err, taskpolicy.ErrForbidden) {
		t.Fatalf("non-owner admitted: %v", err)
	}
	q.WorkloadID = "automation"
	if _, err := m.CreatePersonalProviderTask(owner, q); !errors.Is(err, taskpolicy.ErrForbidden) {
		t.Fatalf("explicit workload admitted: %v", err)
	}
	if len(repository.records) != 0 {
		t.Fatal("a denied request persisted a task")
	}
}

type disabledOfficialTaskPolicy struct{}

func (disabledOfficialTaskPolicy) ListModelPolicies(context.Context, iam.Principal, string) ([]modelpolicy.ModelPolicy, error) {
	return []modelpolicy.ModelPolicy{{ModelKey: "personal-openai:gpt-5.4", Enabled: false}}, nil
}

func TestOfficialTaskUsesExistingWorkspaceModelPolicy(t *testing.T) {
	m, repository, _, q := creationPolicyFixture(t)
	m.modelPolicies = disabledOfficialTaskPolicy{}
	q.ModelRef = taskcontract.ModelRef{GatewayID: "personal-openai", Model: "gpt-5.4"}
	ctx := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: q.CreatedByUserID, WorkspaceIDs: []string{q.WorkspaceID}})
	if _, err := m.CreatePersonalProviderTask(ctx, q); !errors.Is(err, taskpolicy.ErrDisabled) {
		t.Fatalf("disabled model bypassed workspace policy: %v", err)
	}
	if len(repository.records) != 0 {
		t.Fatal("policy refusal persisted a Task")
	}
}

func TestOfficialTaskIDEAndQuestionCannotContinueWithoutOwnerAndFrozenKey(t *testing.T) {
	runner := &questionRunner{result: runnerport.Execution{Questions: []uq.Question{workflowQuestion()}}}
	m := questionManager(runner)
	m.authorizeCreation, m.modelPolicies = allowTaskCreationForTest, allowTaskModelsForTest{}
	registry := credentialRegistryFixture(t)
	m.personalProviderModels = registry
	q := questionResponse()
	owner := iam.Principal{SubjectID: q.RequestedByUserID, WorkspaceIDs: []string{q.WorkspaceID}}
	ownerCtx := iam.WithPrincipal(t.Context(), owner)
	ref := llmgateway.ModelRef{GatewayID: "personal-openai", Model: "gpt-5.4"}
	key, err := registry.SetPersonalModelKey(ownerCtx, llmgateway.SetCredentialRequest{GatewayID: ref.GatewayID, APIKey: "owner-key"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := llmgateway.WithPersonalProviderModels(llmgateway.WithWorkspaceModelScope(ownerCtx, q.WorkspaceID))
	resolved, err := registry.ResolveForUser(ctx, owner.SubjectID, ref)
	if err != nil {
		t.Fatal(err)
	}
	m.records = map[string]persistedRecord{q.TaskID: {
		WorkspaceID: q.WorkspaceID, Model: modelSelection(resolved),
		Request: CreateRequest{WorkspaceID: q.WorkspaceID, CreatedByUserID: owner.SubjectID, ModelRef: ref, PersonalProviderModel: true},
	}}
	assertOfficialTaskContinuation(t, m, runner, ownerCtx, nil)
	foreign := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "another-user", WorkspaceIDs: []string{q.WorkspaceID}})
	assertOfficialTaskContinuation(t, m, runner, foreign, taskpolicy.ErrForbidden)
	if _, err = registry.DeletePersonalModelKey(ownerCtx, llmgateway.DeleteCredentialRequest{GatewayID: ref.GatewayID, ExpectedRevision: key.Revision}); err != nil {
		t.Fatal(err)
	}
	assertOfficialTaskContinuation(t, m, runner, ownerCtx, llmgateway.ErrSecretUnavailable)
	if err = m.ApplyIDEIntent(ownerCtx, q.WorkspaceID, q.TaskID, q.WorkNodeID, owner.SubjectID, "stop", ""); err != nil {
		t.Fatalf("revocation blocked stop: %v", err)
	}
	if _, ok := runner.applied.Command.(runnerport.StopSessionCommand); !ok {
		t.Fatal("stop did not reach Runner")
	}
}

func assertOfficialTaskContinuation(t *testing.T, m *Manager, runner *questionRunner, ctx context.Context, expected error) {
	t.Helper()
	q := questionResponse()
	before := runner.calls
	for _, intent := range []string{"followup", "intervene"} {
		if err := m.ApplyIDEIntent(ctx, q.WorkspaceID, q.TaskID, q.WorkNodeID, q.RequestedByUserID, intent, "message"); !errors.Is(err, expected) {
			t.Fatalf("IDE %s: got %v, want %v", intent, err, expected)
		}
	}
	if _, err := m.RespondTaskQuestion(ctx, q); !errors.Is(err, expected) {
		t.Fatalf("answer: got %v, want %v", err, expected)
	}
	if expected != nil && runner.calls != before || expected == nil && runner.calls != before+3 {
		t.Fatalf("unexpected Runner calls: %d", runner.calls-before)
	}
}
