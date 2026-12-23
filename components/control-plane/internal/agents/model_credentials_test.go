package agentsservice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// fakeCredentials 是一个内存中的模型网关：每个 (来源, 版本) 有一个密钥，current 是当前生效的版本。
type fakeCredentials struct {
	current  uint64
	source   string
	modelID  string
	secrets  map[string]string
	bindErr  error
	unpriced bool
	resolved []automation.ModelBinding
}

func TestAdmissionBindsSameModelForEachRuntimeOnce(t *testing.T) {
	credentials := newFakeCredentials()
	service := Service{Credentials: credentials}
	def := automation.Definition{WorkspaceID: "w", Graph: automation.Graph{WorkNodes: []automation.Node{
		{Model: "gateway::model", RuntimeID: "codex"},
		{Model: "gateway::model", RuntimeID: "deepseek"},
		{Model: "gateway::model", RuntimeID: "codex"},
	}}}
	bindings, err := service.bindModels(t.Context(), def)
	if err != nil || len(bindings) != 2 {
		t.Fatalf("runtime selections were merged or duplicated: %+v, %v", bindings, err)
	}
	if err := automation.CheckModelBindings(def, bindings); err != nil {
		t.Fatal(err)
	}
}

func newFakeCredentials() *fakeCredentials {
	return &fakeCredentials{current: 1, source: automation.CredentialSourceWorkspace, modelID: "model-id", secrets: map[string]string{"workspace/1": "test-secret-one"}}
}

// rotate 增加一个新版本并让它生效。旧版本仍然可以解析。
func (f *fakeCredentials) rotate(secret string) {
	f.current++
	f.secrets[fmt.Sprintf("%s/%d", f.source, f.current)] = secret
}

func (f *fakeCredentials) Bind(_ context.Context, workspace, ref, runtimeID string) (automation.ModelBinding, error) {
	if f.bindErr != nil {
		return automation.ModelBinding{}, f.bindErr
	}
	gateway, model, err := automation.ParseModelKey(ref)
	if err != nil || workspace != "w" {
		return automation.ModelBinding{}, ErrModelBindingChanged
	}
	binding := automation.ModelBinding{Ref: ref, RuntimeID: runtimeID, GatewayID: gateway, Model: model, ModelID: f.modelID, Protocol: "openai-responses", GatewayRevision: 3, CredentialRevision: f.current, CredentialSource: f.source, Pricing: automation.PricingSnapshot{Prices: automation.PricingRates{Input: 1}}}
	if f.unpriced {
		binding.Pricing = automation.PricingSnapshot{}
	}
	return binding, nil
}

func (f *fakeCredentials) Resolve(_ context.Context, workspace string, binding automation.ModelBinding) (automation.ModelCredential, error) {
	f.resolved = append(f.resolved, binding)
	secret, ok := f.secrets[fmt.Sprintf("%s/%d", binding.CredentialSource, binding.CredentialRevision)]
	if !ok || workspace != "w" {
		return automation.ModelCredential{}, ErrModelCredential
	}
	current := binding
	current.ModelID = f.modelID
	return automation.ModelCredential{ModelBinding: current, BaseURL: "https://gateway.example/v1", Secret: automation.Secret(secret)}, nil
}

// credentialFixture 返回一个已发布 revision 的服务和一个排队的 Run。
func credentialFixture(t *testing.T) (*Service, *memoryStore, *fakeWorker, *fakeCredentials) {
	t.Helper()
	def := definition()
	def.Revision = 1
	revision, err := automation.Freeze(def, nil)
	if err != nil {
		t.Fatal(err)
	}
	store := &memoryStore{definition: def, revision: revision}
	worker := &fakeWorker{}
	credentials := newFakeCredentials()
	service := &Service{Gate: fixtureGate(), Principals: fixturePrincipals, Agents: fixtureHubAgents{}, Store: store, Workers: worker, Credentials: credentials, Resolve: func(context.Context, iam.Principal, automation.Definition) ([]automation.Capability, error) {
		return nil, nil
	}}
	return service, store, worker, credentials
}

func invokeFixture(t *testing.T, service *Service) automation.Run {
	t.Helper()
	run, err := service.invokeDirect(t.Context(), principal(iam.WorkspaceMember), "w", "cowork-definition", 1, map[string]any{"value": "a"}, "key", nil)
	if err != nil {
		t.Fatal(err)
	}
	return run
}

// 准入冻结当前版本；密钥轮换后派发仍使用冻结版本，Run 中没有密钥。
func TestDispatchSendsFrozenModelCredential(t *testing.T) {
	service, store, worker, credentials := credentialFixture(t)
	run := invokeFixture(t, service)
	if len(run.Models) != 1 || run.Models[0].Ref != "gateway::model" || run.Models[0].CredentialRevision != 1 {
		t.Fatalf("admitted models = %+v", run.Models)
	}
	credentials.rotate("test-secret-two")
	worker.result = automation.Run{ID: run.ID, WorkspaceID: "w", Digest: run.Digest, Status: "running", ExecutionGeneration: 1}
	if err := service.reconcile(t.Context(), store.run); err != nil {
		t.Fatal(err)
	}
	sent := worker.request.Models
	if len(sent) != 1 || sent[0].Secret.Reveal() != "test-secret-one" || sent[0].BaseURL == "" || sent[0].CredentialRevision != 1 || sent[0].Pricing.Prices.Input != 1 {
		t.Fatalf("sent credentials = %v", sent)
	}
	if err := automation.CheckModelCredentials(store.revision.Definition, sent); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(store.run)
	if strings.Contains(string(raw), "test-secret") || len(store.run.Models) != 1 || store.run.Status != "running" {
		t.Fatalf("persisted run = %s", raw)
	}
	// 新 Run 使用轮换后的版本。
	store.key = ""
	next := invokeFixture(t, service)
	if next.Models[0].CredentialRevision != 2 {
		t.Fatalf("new run revision = %d", next.Models[0].CredentialRevision)
	}
}

// 准入时模型不能使用返回 ErrForbidden；依赖故障原样返回；没有配置凭据服务时不冻结绑定。
func TestInvokeModelAdmission(t *testing.T) {
	service, _, _, credentials := credentialFixture(t)
	credentials.bindErr = ErrModelCredential
	if _, err := service.invokeDirect(t.Context(), principal(iam.WorkspaceMember), "w", "cowork-definition", 1, map[string]any{"value": "a"}, "key", nil); !errors.Is(err, ErrModelCredential) {
		t.Fatalf("unusable model: %v", err)
	}
	outage := errors.New("database down")
	credentials.bindErr = outage
	if _, err := service.invokeDirect(t.Context(), principal(iam.WorkspaceMember), "w", "cowork-definition", 1, map[string]any{"value": "a"}, "key", nil); !errors.Is(err, outage) {
		t.Fatalf("outage: %v", err)
	}
	service.Credentials = nil
	if run := invokeFixture(t, service); run.Models != nil {
		t.Fatalf("models without credentials = %+v", run.Models)
	}
}

// 没有配置 ModelCredentials 时，用到模型的 Run 在派发时失败，不发往 Worker：Worker 没有自己的模型配置。
func TestDispatchWithoutModelCredentialsFails(t *testing.T) {
	service, store, worker, _ := credentialFixture(t)
	service.Credentials = nil
	run := invokeFixture(t, service)
	if err := service.reconcile(t.Context(), run); err != nil {
		t.Fatal(err)
	}
	if worker.starts != 0 || store.run.Status != "failed" || !strings.Contains(store.run.Failure, CodeModelUnusable) {
		t.Fatalf("starts=%d status=%q failure=%q", worker.starts, store.run.Status, store.run.Failure)
	}
}

// 未冻结模型绑定的 Run 不能按当前凭据重新绑定。
func TestDispatchRejectsMissingModelBindings(t *testing.T) {
	service, store, worker, _ := credentialFixture(t)
	run := invokeFixture(t, service)
	run.Models = nil
	store.run = run
	if err := service.reconcile(t.Context(), run); err != nil {
		t.Fatal(err)
	}
	if worker.starts != 0 || store.run.Status != "failed" || !strings.Contains(store.run.Failure, CodeModelBindingChanged) {
		t.Fatal(store.run, worker.starts)
	}
}

// 冻结的版本不可用或模型身份变化时，派发让 Run 失败；依赖故障让 Run 留在队列中。
func TestDispatchRefusesUnusableFrozenModel(t *testing.T) {
	for name, tc := range map[string]struct {
		mutate func(*automation.Run, *fakeCredentials)
		want   string
	}{
		"credential removed": {func(_ *automation.Run, f *fakeCredentials) { delete(f.secrets, "workspace/1") }, CodeModelUnusable},
		"model changed":      {func(_ *automation.Run, f *fakeCredentials) { f.modelID = "other-model" }, CodeModelBindingChanged},
		"binding mismatch":   {func(r *automation.Run, _ *fakeCredentials) { r.Models[0].Ref = "gateway::other" }, CodeModelBindingChanged},
	} {
		t.Run(name, func(t *testing.T) {
			service, store, worker, credentials := credentialFixture(t)
			invokeFixture(t, service)
			tc.mutate(&store.run, credentials)
			if err := service.reconcile(t.Context(), store.run); err != nil {
				t.Fatal(err)
			}
			if store.run.Status != "failed" || !strings.Contains(store.run.Failure, tc.want) || worker.starts != 0 {
				t.Fatalf("status=%q failure=%q starts=%d", store.run.Status, store.run.Failure, worker.starts)
			}
		})
	}
}

// 恢复只按冻结的版本解析：轮换后恢复请求仍带旧版本的密钥；冻结版本不可用时拒绝恢复。
func TestRecoveryUsesFrozenModelRevision(t *testing.T) {
	service, store, worker := recoveryFixture(t)
	credentials := newFakeCredentials()
	service.Credentials = credentials
	binding, _ := credentials.Bind(t.Context(), "w", "gateway::model", "")
	store.run.Models = []automation.ModelBinding{binding}
	credentials.rotate("test-secret-two")
	recovered := store.run
	recovered.ExecutionGeneration, recovered.Status = 2, "running"
	recovered.Models = nil
	var sent []automation.ModelCredential
	worker.recover = func(_ context.Context, request automation.ExecuteRequest) (automation.Run, error) {
		sent = request.Models
		return recovered, nil
	}
	if _, err := service.Recover(t.Context(), principal(iam.WorkspaceMember), "w", store.run.ID, "recover-1", 1); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 || sent[0].Secret.Reveal() != "test-secret-one" || len(store.run.Models) != 1 || store.run.Models[0].CredentialRevision != 1 {
		t.Fatalf("recovery sent=%v run=%+v", sent, store.run.Models)
	}
	for _, binding := range credentials.resolved {
		if binding.CredentialRevision != 1 {
			t.Fatalf("recovery resolved revision %d", binding.CredentialRevision)
		}
	}

	service, store, worker = recoveryFixture(t)
	credentials = newFakeCredentials()
	service.Credentials = credentials
	binding, _ = credentials.Bind(t.Context(), "w", "gateway::model", "")
	store.run.Models = []automation.ModelBinding{binding}
	delete(credentials.secrets, "workspace/1")
	worker.recover = func(context.Context, automation.ExecuteRequest) (automation.Run, error) {
		t.Fatal("recovery reached the Worker without a usable credential")
		return automation.Run{}, nil
	}
	if _, err := service.Recover(t.Context(), principal(iam.WorkspaceMember), "w", store.run.ID, "recover-2", 1); !errors.Is(err, ErrInvalid) {
		t.Fatalf("recovery without credential: %v", err)
	}
}
