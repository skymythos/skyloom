package remotetask

import (
	"context"
	"errors"
	"testing"
	"time"

	serverless "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/function"
	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	modelpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/policy"
)

type creationModelPolicies struct {
	enabled bool
	err     error
}

func (p *creationModelPolicies) ListModelPolicies(context.Context, iam.Principal, string) ([]modelpolicy.ModelPolicy, error) {
	return []modelpolicy.ModelPolicy{{ModelKey: "gateway:model", Enabled: p.enabled}}, p.err
}

func creationPolicyFixture(t *testing.T) (*Manager, *memoryRecordRepository, *creationModelPolicies, taskcontract.CreateRequest) {
	t.Helper()
	repository := newMemoryRecordRepository()
	policies := &creationModelPolicies{enabled: true}
	manager := &Manager{ctx: t.Context(), creationRepository: repository, now: time.Now, records: map[string]persistedRecord{}, authorizeCreation: allowTaskCreationForTest, modelPolicies: policies, resolveGit: testGitResolver, resolveModel: availableCreationModel}
	request := taskcontract.CreateRequest{WorkspaceID: "workspace-a", CreatedByUserID: "user-a", Repository: "https://example.test/repo", BaseBranch: "main", ModelRef: taskcontract.ModelRef{GatewayID: "gateway", Model: "model"}}
	return manager, repository, policies, request
}

func TestCreateAndRebuildUseCurrentPolicyBeforeAcceptance(t *testing.T) {
	manager, repository, policies, request := creationPolicyFixture(t)
	originalID, err := manager.Create(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	policies.enabled = false
	for _, runtime := range []string{"", "serverless"} {
		request.RuntimeClass = runtime
		if _, err := manager.Create(t.Context(), request); !errors.Is(err, taskpolicy.ErrDisabled) {
			t.Fatalf("Create(%q) error = %v", runtime, err)
		}
	}
	if _, err := manager.Rebuild(t.Context(), request.WorkspaceID, originalID, request.CreatedByUserID); !errors.Is(err, taskpolicy.ErrDisabled) {
		t.Fatalf("Rebuild error = %v", err)
	}
	if len(repository.records) != 1 || len(repository.jobs) != 1 {
		t.Fatal("denied creation persisted a task or job")
	}
}

func TestCreationWorkerRechecksAuthorizationBeforeProvisioning(t *testing.T) {
	for _, test := range []struct {
		name      string
		rejection error
		code      string
		retryable bool
	}{
		{"membership revoked", taskpolicy.ErrForbidden, "actor_not_authorized", false},
		{"organization archived", taskpolicy.ErrOrganizationInactive, "organization_inactive", false},
		{"model disabled", taskpolicy.ErrDisabled, "model_disabled", false},
		{"token exhausted", taskpolicy.ErrTokenExhausted, "model_token_quota_exhausted", false},
		{"cost exhausted", taskpolicy.ErrCostExhausted, "model_cost_quota_exhausted", false},
		{"policy unavailable", taskpolicy.ErrUnavailable, "model_policy_unavailable", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			manager, repository, policies, request := creationPolicyFixture(t)
			taskID, err := manager.Create(t.Context(), request)
			if err != nil {
				t.Fatal(err)
			}
			if test.rejection == taskpolicy.ErrDisabled {
				policies.enabled = false
			} else {
				manager.authorizeCreation = func(context.Context, CreateRequest) (context.Context, error) { return nil, test.rejection }
			}
			lease, err := repository.ClaimCreation(t.Context(), creationClaimRequest{WorkerID: "test", LeaseTTL: time.Minute})
			if err != nil {
				t.Fatal(err)
			}
			// 没有 Provider：策略拒绝必须在资源创建之前结束，且不能丢失持久作业结果。
			manager.processCreation(lease)
			record, err := repository.Get(t.Context(), taskID)
			if err != nil {
				t.Fatal(err)
			}
			want := CreationFailed
			if test.retryable {
				want = CreationRetrying
			}
			if record.Creation.Status != want || record.Creation.Failure == nil || record.Creation.Failure.Code != test.code || record.Creation.Failure.Retryable != test.retryable {
				t.Fatalf("creation = %#v", record.Creation)
			}
		})
	}
}

func TestCreationRequiresAuthorizationDependencies(t *testing.T) {
	for _, config := range []Config{{}, {AuthorizeCreation: allowTaskCreationForTest}, {ModelPolicies: allowTaskModelsForTest{}}} {
		if _, err := New(t.Context(), config); err == nil {
			t.Fatal("missing policy dependencies accepted")
		}
	}
	manager, repository, _, request := creationPolicyFixture(t)
	manager.authorizeCreation = func(ctx context.Context, _ CreateRequest) (context.Context, error) { return ctx, nil }
	if _, err := manager.Create(t.Context(), request); !errors.Is(err, taskpolicy.ErrForbidden) {
		t.Fatalf("unbound principal error = %v", err)
	}
	if len(repository.jobs) != 0 {
		t.Fatal("unauthorized task was queued")
	}
}

// 此仓储只替代 Serverless 持久化边界；Invoke、Task Create 和策略判定都使用真实实现。
type policyInvocationRepository struct {
	serverless.Repository
	function   serverless.Function
	invocation serverless.Invocation
}

func (r *policyInvocationRepository) GetFunction(context.Context, string, string) (serverless.Function, error) {
	return r.function, nil
}
func (r *policyInvocationRepository) SaveInvocation(_ context.Context, v serverless.Invocation) error {
	r.invocation = v
	return nil
}
func (r *policyInvocationRepository) UpdateInvocation(_ context.Context, v serverless.Invocation) error {
	r.invocation = v
	return nil
}

type policyPublishedFlow struct{}

func (policyPublishedFlow) Get(context.Context, string, string) (flowregistry.Definition, error) {
	return flowregistry.Definition{Name: "test-flow", Releases: []flowregistry.Release{{Version: "1.0.0", Spec: flowregistry.Spec{}}}}, nil
}

func TestServerlessInvocationUsesTaskPolicyAndRecordsDenial(t *testing.T) {
	manager, repository, policies, request := creationPolicyFixture(t)
	policies.enabled = false
	invocations := &policyInvocationRepository{function: serverless.Function{ID: "function-a", WorkspaceID: request.WorkspaceID, Name: "test", Enabled: true, FlowID: "test-flow", FlowVersion: "1.0.0", Repository: request.Repository, BaseBranch: request.BaseBranch, GatewayID: "gateway", Model: "model"}}
	service, err := serverless.New(invocations, manager.Application().Tasks, policyPublishedFlow{})
	if err != nil {
		t.Fatal(err)
	}
	principal := iam.Principal{SubjectID: request.CreatedByUserID, WorkspaceIDs: []string{request.WorkspaceID}}
	invocation, err := service.Invoke(iam.WithPrincipal(t.Context(), principal), principal, serverless.InvokeRequest{WorkspaceID: request.WorkspaceID, FunctionID: "function-a"})
	if !errors.Is(err, taskpolicy.ErrDisabled) || invocation.Status != "failed" || invocation.TaskID != "" || invocations.invocation.Status != "failed" {
		t.Fatalf("Invoke=%#v error=%v stored=%#v", invocation, err, invocations.invocation)
	}
	if len(repository.jobs) != 0 {
		t.Fatal("denied invocation queued a task")
	}
}
