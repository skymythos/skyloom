package remotetask

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	modelpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/policy"
	observabilityrun "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	observabilityruntest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/observabilityruntest"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

type modelMessageRunner struct {
	runnerport.Client
	commands []runnerport.ApplyCommandRequest
}

func (r *modelMessageRunner) ApplyCommand(_ context.Context, request runnerport.ApplyCommandRequest) (runnerport.Execution, error) {
	r.commands = append(r.commands, request)
	return runnerport.Execution{}, nil
}

func TestSessionModelAuthorizationFreezesOnlyFollowup(t *testing.T) {
	for _, force := range []bool{false, true} {
		t.Run(map[bool]string{false: "queue", true: "intervene"}[force], func(t *testing.T) {
			record := validV1PersistedRecord()
			record.Model.Protocol = "openai-responses"
			runner := &modelMessageRunner{}
			resolved := llmgateway.ResolvedModel{GatewayID: record.Model.GatewayID, GatewayRevision: record.Model.GatewayRevision, CredentialRevision: record.Model.CredentialRevision, Model: "review", ProviderID: "openai", ModelID: "gpt-review", Protocol: runnerv1.ModelProtocolOpenAIResponses, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}, Secret: "must-not-leak"}
			manager := &Manager{routes: map[string]*route{record.TaskID: {workspaceID: record.WorkspaceID, runner: runner}}, records: map[string]persistedRecord{record.TaskID: record}, authorizeCreation: allowTaskCreationForTest, modelPolicies: allowTaskModelsForTest{}, resolveModel: func(context.Context, string, llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
				return resolved, nil
			}}
			reference := taskcontract.ModelRef{GatewayID: record.Model.GatewayID, Model: "review"}
			send := func(user string) error {
				return manager.SendSessionMessageWithModel(t.Context(), record.WorkspaceID, record.TaskID, "code", user, "session-1", "next", reference, force)
			}
			if err := send("other-user"); !errors.Is(err, taskpolicy.ErrForbidden) {
				t.Fatalf("wrong owner: %v", err)
			}
			manager.authorizeCreation = func(context.Context, CreateRequest) (context.Context, error) { return nil, taskpolicy.ErrForbidden }
			if err := send("user-1"); !errors.Is(err, taskpolicy.ErrForbidden) {
				t.Fatalf("revoked access: %v", err)
			}
			manager.authorizeCreation = allowTaskCreationForTest
			manager.modelPolicies = limitedSessionModelPolicies{}
			if err := send("user-1"); !errors.Is(err, taskcontract.ErrSessionModelUnavailable) {
				t.Fatalf("mixed model quota must fail closed: %v", err)
			}
			manager.modelPolicies = allowTaskModelsForTest{}
			resolved.CredentialRevision++
			if err := send("user-1"); !errors.Is(err, taskcontract.ErrSessionModelUnavailable) {
				t.Fatalf("credential drift: %v", err)
			}
			resolved.CredentialRevision--
			if len(runner.commands) != 0 {
				t.Fatal("rejected request reached runner")
			}
			if err := send("user-1"); err != nil {
				t.Fatal(err)
			}
			if len(runner.commands) != 1 {
				t.Fatal("expected one command")
			}
			command := runner.commands[0]
			var raw []byte
			var session string

			value, ok := command.Command.(runnerport.SessionModelMessageCommand)
			if !ok || value.Force != force {
				t.Fatal("expected model-specific command")
			}
			raw, session = value.ModelSelectionJSON, value.ExpectedSessionID

			var selection ModelSelection
			if err := json.Unmarshal(raw, &selection); err != nil {
				t.Fatal(err)
			}
			if selection.ModelID != "gpt-review" || session != "session-1" || command.RequestedByUserID != "user-1" || strings.Contains(string(raw), resolved.Secret) {
				t.Fatalf("invalid followup snapshot %s", raw)
			}
			if manager.records[record.TaskID].Model.ModelID != record.Model.ModelID {
				t.Fatal("initial Task model changed")
			}
		})
	}
}

type limitedSessionModelPolicies struct{}

func (limitedSessionModelPolicies) ListModelPolicies(context.Context, iam.Principal, string) ([]modelpolicy.ModelPolicy, error) {
	return []modelpolicy.ModelPolicy{{ModelKey: "gateway-1:coding", Enabled: true, MonthlyTokenLimit: 10000}}, nil
}

func TestSameModelContinuationWithMonthlyQuotaIsNotTreatedAsModelSwitch(t *testing.T) {
	record := validV1PersistedRecord()
	record.Model.Protocol = "openai-responses"
	runner := &modelMessageRunner{}
	manager := &Manager{routes: map[string]*route{record.TaskID: {workspaceID: record.WorkspaceID, runner: runner}}, records: map[string]persistedRecord{record.TaskID: record}, authorizeCreation: allowTaskCreationForTest, modelPolicies: limitedSessionModelPolicies{}, resolveModel: func(context.Context, string, llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
		return llmgateway.ResolvedModel{GatewayID: record.Model.GatewayID, GatewayRevision: record.Model.GatewayRevision, CredentialRevision: record.Model.CredentialRevision, Model: record.Model.Profile, ProviderID: record.Model.ProviderID, ModelID: record.Model.ModelID, Protocol: runnerv1.ModelProtocolOpenAIResponses, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}}, nil
	}}
	reference := taskcontract.ModelRef{GatewayID: record.Model.GatewayID, Model: record.Model.Profile}
	manager.observabilityRuns = observabilityrun.NewService(observabilityruntest.NewMemoryRepository(), time.Now)
	if err := manager.SendSessionMessageWithModel(t.Context(), record.WorkspaceID, record.TaskID, "code", record.Request.CreatedByUserID, "session-1", "continue", reference, false); err != nil {
		t.Fatal(err)
	}
	if len(runner.commands) != 1 {
		t.Fatal("same-model message rejected")
	}
}

// 使用真实 Registry 验证用户凭据边界，避免忽略 resolver 身份参数的替身掩盖续聊故障。
func TestSessionModelFollowupResolvesOwnerCredential(t *testing.T) {
	registry, err := llmgateway.New(llmgateway.Config{
		Path:          filepath.Join(t.TempDir(), "gateways.json"),
		EncryptionKey: []byte("0123456789abcdef0123456789abcdef"),
	})
	if err != nil {
		t.Fatal(err)
	}
	record := validV1PersistedRecord()
	admin := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RoleSystemAdmin}})
	_, err = registry.Save(admin, llmgateway.SaveRequest{Gateway: llmgateway.Gateway{
		ID: record.Model.GatewayID, Name: "Session models", BaseURL: "https://gateway.example/v1",
		Models: map[string]llmgateway.Model{
			"coding": {ProviderID: "openai", ModelID: "coding-model", Protocol: runnerv1.ModelProtocolOpenAIResponses, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}},
			"review": {ProviderID: "openai", ModelID: "review-model", Protocol: runnerv1.ModelProtocolOpenAIResponses, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}},
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	owner := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: record.Request.CreatedByUserID, WorkspaceIDs: []string{record.WorkspaceID}})
	if _, err := registry.SetCurrent(owner, llmgateway.SetCredentialRequest{GatewayID: record.Model.GatewayID, APIKey: "owner-test-secret"}); err != nil {
		t.Fatal(err)
	}
	resolved, err := registry.ResolveForUser(owner, record.Request.CreatedByUserID, record.Request.ModelRef)
	if err != nil {
		t.Fatal(err)
	}
	record.Model = modelSelection(resolved)
	for _, model := range []string{"coding", "review"} {
		for _, force := range []bool{false, true} {
			t.Run(model+"/"+map[bool]string{false: "queue", true: "intervene"}[force], func(t *testing.T) {
				runner := &modelMessageRunner{}
				manager := &Manager{
					routes:            map[string]*route{record.TaskID: {workspaceID: record.WorkspaceID, runner: runner}},
					records:           map[string]persistedRecord{record.TaskID: record},
					authorizeCreation: allowTaskCreationForTest, modelPolicies: allowTaskModelsForTest{},
					resolveModel: registry.ResolveForUser,
				}
				reference := taskcontract.ModelRef{GatewayID: record.Model.GatewayID, Model: model}
				if err := manager.SendSessionMessageWithModel(owner, record.WorkspaceID, record.TaskID, "deliver", record.Request.CreatedByUserID, "session-1", "continue", reference, force); err != nil {
					t.Fatalf("owner with available model cannot continue session: %v", err)
				}
				if len(runner.commands) != 1 {
					t.Fatalf("runner commands = %d, want 1", len(runner.commands))
				}
				command := runner.commands[0].Command.(runnerport.SessionModelMessageCommand)
				var selection ModelSelection
				if err := json.Unmarshal(command.ModelSelectionJSON, &selection); err != nil {
					t.Fatal(err)
				}
				if selection.Profile != model || command.Force != force || command.ExpectedSessionID != "session-1" || strings.Contains(string(command.ModelSelectionJSON), "owner-test-secret") {
					t.Fatal("followup selection, session binding, or credential isolation is incorrect")
				}
			})
		}
	}
}
