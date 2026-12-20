package application

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/sessionmcp"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/sessionmodel"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
)

// 本地配置只是显式测试模型种子；凭据只在内存与正式RunRequest中流动，不写入证据。
type projectRealModel struct {
	lock   workspaceagent.ModelLock
	frozen modelconfig.FrozenModel
}

type projectRealProvider struct {
	API, BaseURL, APIKey string
	Models               []struct {
		ID                       string
		ContextWindow, MaxTokens int
	}
}

func readProjectRealCatalog(t *testing.T) map[string]projectRealProvider {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	path := os.Getenv("FUSION_PROJECT_REAL_MODEL_CONFIG")
	if path == "" {
		path = filepath.Join(home, ".pi", "agent", "models.json")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal("read explicitly selected Pi model configuration")
	}
	var catalog struct {
		Providers map[string]projectRealProvider
	}
	if json.Unmarshal(data, &catalog) != nil {
		t.Fatal("invalid Pi model configuration")
	}
	return catalog.Providers
}

func loadProjectRealModel(t *testing.T) projectRealModel {
	t.Helper()
	catalog := readProjectRealCatalog(t)
	selection := os.Getenv("FUSION_PROJECT_REAL_MODEL")
	if selection == "" {
		selection = "apigo/deepseek-v4.1-flash-1017"
	}
	provider, model, ok := strings.Cut(selection, "/")
	if !ok {
		t.Fatal("real model must be provider/model")
	}
	p, ok := catalog[provider]
	if !ok || p.API != "anthropic-messages" {
		t.Fatal("selected real model provider is unavailable or incompatible")
	}
	key := p.APIKey
	if name, reference := strings.CutPrefix(key, "$"); reference {
		key = os.Getenv(name)
	}
	if key == "" || strings.ContainsAny(key, "\r\n\x00") {
		t.Fatal("selected real model credential is unavailable")
	}
	for _, m := range p.Models {
		if m.ID != model {
			continue
		}
		if m.ContextWindow <= 0 || m.MaxTokens <= 0 {
			t.Fatal("real model capabilities are missing")
		}
		lock := workspaceagent.ModelLock{GatewayID: provider, GatewayRevision: 1, CredentialRevision: 1, LogicalModel: model, ProviderID: provider, ModelID: model, Protocol: modelconfig.ModelProtocolAnthropicMessages, BaseURL: p.BaseURL, ContextWindowTokens: m.ContextWindow, MaxOutputTokens: m.MaxTokens}
		return projectRealModel{lock, modelconfig.FrozenModel{Protocol: lock.Protocol, BaseURL: lock.BaseURL, APIKey: key, Model: model, Capabilities: modelv1.Capabilities{ContextWindowTokens: m.ContextWindow, MaxOutputTokens: m.MaxTokens}}}
	}
	t.Fatal("selected real model is not in the configured catalog")
	return projectRealModel{}
}

func (m projectRealModel) Lock(context.Context) (workspaceagent.ModelLock, error) { return m.lock, nil }
func (m projectRealModel) LockDefaultForRuntime(_ context.Context, runtime string) (workspaceagent.ModelLock, error) {
	if runtime != "pi" {
		return workspaceagent.ModelLock{}, workspaceagent.ErrInvalid
	}
	return m.lock, nil
}
func (m projectRealModel) LockModel(ctx context.Context, ref workspaceagent.ModelRef, runtime string) (workspaceagent.ModelLock, error) {
	if ref.GatewayID != m.lock.GatewayID || ref.Model != m.lock.LogicalModel {
		return workspaceagent.ModelLock{}, workspaceagent.ErrForbidden
	}
	return m.LockDefaultForRuntime(ctx, runtime)
}
func (m projectRealModel) SelectThreadModel(ctx context.Context, ref *workspaceagent.ModelRef, runtime string) (workspaceagent.ModelRef, string, error) {
	if ref == nil {
		ref = &workspaceagent.ModelRef{GatewayID: m.lock.GatewayID, Model: m.lock.LogicalModel}
	}
	if runtime == "" {
		runtime = "pi"
	}
	if _, err := m.LockModel(ctx, *ref, runtime); err != nil {
		return workspaceagent.ModelRef{}, "", err
	}
	return *ref, runtime, nil
}
func (m projectRealModel) Resolve(_ context.Context, lock workspaceagent.ModelLock) (modelconfig.FrozenModel, error) {
	if !lock.Equal(m.lock) {
		return modelconfig.FrozenModel{}, workspaceagent.ErrForbidden
	}
	return m.frozen, nil
}

type projectRealMemory struct{ dualEndPersonalMemory }

func (projectRealMemory) GetSnapshot(_ context.Context, _ identity.Principal, id string) (personalmemory.Snapshot, error) {
	if id != "fixture-memory" {
		return personalmemory.Snapshot{}, workspaceagent.ErrNotFound
	}
	return personalmemory.Snapshot{ID: id, SHA256: strings.Repeat("a", 64), Summary: "隔离业务验收项目，无私人资料。"}, nil
}

type rejectProjectSharedRuntime struct{}

func (rejectProjectSharedRuntime) Run(context.Context, agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	return agentruntime.RuntimeResult{}, errors.New("real Project E2E must execute through Runner Pi")
}

// 装配正式Preparer/Direct/LocalCapabilities，平台工具只能由当前运行中的真实Turn调用。
func prepareProjectRealApplication(t *testing.T, f *projectThreadRunnerFixture, model projectRealModel) {
	t.Helper()
	seedReclamationIdentity(t, f)
	hosted := f.local.PostgresRepository
	hub, err := conversationworkspace.New(conversationworkspace.Config{AgentSessionModels: sessionmodel.Direct{}, ResolveRuntime: func(context.Context, identity.Principal) (conversationworkspace.RuntimeAccess, error) {
		return conversationworkspace.RuntimeAccess{RuntimeEndpoint: conversationworkspace.RuntimeEndpoint{BaseURL: "http://" + f.address.Load().(string), Generation: 7}}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	f.client = hub.AgentConversations(f.identities.ResolveActivePrincipal)
	modes, err := workspaceagent.NewActionModeService(hosted)
	if err != nil {
		t.Fatal(err)
	}
	preparer, err := workspaceagent.NewLocalRequestPreparer(workspaceagent.LocalRequestPreparerConfig{Principals: f.identities, Models: model, PersonalMemory: projectRealMemory{}, ActionModes: modes, Transport: f.client})
	if err != nil {
		t.Fatal(err)
	}
	f.local, err = workspaceagent.NewLocalConversationRepository(workspaceagent.LocalConversationRepositoryConfig{Repository: hosted, Transport: f.client, Prepare: preparer.Prepare})
	if err != nil {
		t.Fatal(err)
	}
	// 与正式动作装配一致：会话策略从Runner读取；Preparer只读PG的Workspace上限。
	modes, err = workspaceagent.NewActionModeService(f.local)
	if err != nil {
		t.Fatal(err)
	}
	turns, err := workspaceagent.New(f.local)
	if err != nil {
		t.Fatal(err)
	}
	contexts, err := workspaceagent.NewContextAssembler(projectRealMemory{})
	if err != nil {
		t.Fatal(err)
	}
	f.app, err = workspaceagent.NewApplication(turns, contexts, model)
	if err != nil {
		t.Fatal(err)
	}
	for _, err = range []error{f.app.SetConversationWorkspace(hub), f.app.SetAgentSessionResolver(workspaceagent.BuiltinAgentSessionResolver{}), f.app.SetActionModeService(modes), f.app.SetProjectDispatch(hosted, f.identities), f.app.SetRepositoryCloneJobs(hosted)} {
		if err != nil {
			t.Fatal(err)
		}
	}
	attachProjectRealTools(t, f, model, modes)
}

func attachProjectRealTools(t *testing.T, f *projectThreadRunnerFixture, model projectRealModel, modes *workspaceagent.ActionModeService) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	registry, err := sessionmcp.New("http://" + listener.Addr().String())
	if err != nil {
		_ = listener.Close()
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(registry)
	server.Listener = listener
	server.Start()
	t.Cleanup(server.Close)
	worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{Repository: f.local, Runtime: rejectProjectSharedRuntime{}, Principals: f.identities, PersonalMemory: projectRealMemory{}, Models: model, WorkerID: "projects-real-e2e", SessionCapabilities: registry, ProjectTools: projectRealToolTrace{t, f.app}, ActionModes: modes, NativeInteractions: true})
	if err != nil {
		t.Fatal(err)
	}
	f.client.Capabilities = worker.LocalCapabilities
}

type projectRealToolTrace struct {
	t   *testing.T
	app *workspaceagent.Application
}

func (trace projectRealToolTrace) ProjectToolAllowed(ctx context.Context, name string) (bool, error) {
	return trace.app.ProjectToolAllowed(ctx, name)
}

// 仅记录正式工具返回的错误，不改请求、结果、权限或执行顺序，也不记录凭据。
func (trace projectRealToolTrace) ResolveProjectTools(ctx context.Context, p identity.Principal, turn workspaceagent.Turn) ([]agentruntime.RuntimeTool, string, error) {
	tools, prompt, err := trace.app.ResolveProjectTools(ctx, p, turn)
	if err != nil {
		return nil, prompt, err
	}
	definitions := make([]agentruntime.RuntimeToolDefinition, 0, len(tools))
	byName := map[string]agentruntime.RuntimeTool{}
	for _, tool := range tools {
		d := tool.Definition()
		definitions = append(definitions, d)
		byName[d.ProviderName()] = tool
	}
	wrapped, err := agentruntime.NewRuntimeTools(definitions, agentruntime.RuntimeToolExecutorFunc(func(ctx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		result, err := byName[call.Name].Execute(ctx, call)
		if err != nil {
			trace.t.Logf("formal project tool %s rejected: %v", call.Name, err)
		}
		return result, err
	}))
	return wrapped, prompt, err
}
