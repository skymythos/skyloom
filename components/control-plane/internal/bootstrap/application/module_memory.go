package application

import (
	"context"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagenteino "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/eino"
	agentbotremote "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/remote"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/distillationconfig"
	memoryengine "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/engine"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	workflowmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/workflow"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/chatbridge"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

// memoryModule 是记忆域的装配结果：个人记忆、原生引擎、蒸馏、工作流记忆桥和两个 Outbox relay。
type memoryModule struct {
	personal       personalmemory.Service
	storeEngine    *personalmemory.StoreEngine
	nativeEngine   *memoryengine.Engine
	coreCache      *memoryengine.CoreCache
	runtimeEnabled bool
	distillation   *distillationconfig.Service
	workflowBridge workflowmemory.Bridge
	taskRelay      *remotetask.MemoryContributionRelay
	evidenceRelay  *workspaceagent.MemoryEvidenceRelay
	contexts       *workspaceagent.ContextAssembler
	models         *workspaceagent.PlatformModelResolver
}

// memoryDeps 列出记忆域依赖的前序段落产物。
type memoryDeps struct {
	identities         *identity.Service
	pool               *pgxpool.Pool
	repository         *personalmemory.StoreRepository
	projectMemory      *projectMemoryRuntime
	taskRepository     *remotetask.PostgresRepository
	workspaceAgentRepo *workspaceagent.PostgresRepository
	gatewayRegistry    *llmgateway.Registry
}

// buildMemory 创建个人记忆、原生引擎蒸馏、工作流记忆桥、两个 relay，以及 Workspace Agent 的上下文装配器和模型解析器。
func buildMemory(life *lifecycle, deps memoryDeps) (memoryModule, error) {
	runtimeEnabled, err := memoryRuntimeEnabled()
	if err != nil {
		return memoryModule{}, err
	}
	storeEngine, err := personalmemory.NewStoreEngine(deps.projectMemory.store, deps.projectMemory.records)
	if err != nil {
		return memoryModule{}, err
	}
	var completer memoryengine.ChatCompleter
	if deps.gatewayRegistry != nil {
		if chatClient, clientErr := chatbridge.NewPlatformChatClient(deps.gatewayRegistry, nil, slog.Default()); clientErr == nil {
			completer = chatClient
		}
	}
	coreCache := memoryengine.NewCoreCache(15*time.Second, 4096, nil)
	nativeEngine, err := memoryengine.NewEngine(memoryengine.EngineConfig{
		Store:     deps.projectMemory.store,
		Completer: completer,
		PGPool:    deps.pool,
		Cache:     coreCache,
	})
	if err != nil {
		return memoryModule{}, failStartup(1, "configure native memory engine", err)
	}
	personal, err := personalmemory.New(deps.repository, personalmemory.WithEngine(storeEngine))
	if err != nil {
		return memoryModule{}, failStartup(1, "open native memory service", err)
	}
	repository, err := distillationconfig.NewPostgresRepository(deps.projectMemory.records)
	if err != nil {
		return memoryModule{}, err
	}
	module := memoryModule{
		personal:       personal,
		storeEngine:    storeEngine,
		nativeEngine:   nativeEngine,
		coreCache:      coreCache,
		runtimeEnabled: runtimeEnabled,
	}
	module.distillation, err = distillationconfig.New(repository, personal)
	if err != nil {
		return memoryModule{}, err
	}
	module.distillation.SetRuntimeEnabled(runtimeEnabled)
	storeEngine.SetEnabled(module.distillation.Enabled)
	if err = buildMemoryRelays(&module, deps); err != nil {
		return memoryModule{}, err
	}
	return module, nil
}

// buildMemoryRelays 创建工作流记忆桥、两个 relay，以及 Workspace Agent 的上下文装配器和模型解析器。
func buildMemoryRelays(module *memoryModule, deps memoryDeps) error {
	var err error
	module.workflowBridge, err = workflowmemory.NewWithProjectMemoryDistiller(module.personal, deps.projectMemory.backend, module.storeEngine)
	if err != nil {
		return failStartup(1, "configure Workflow Memory bridge", err)
	}
	module.taskRelay, err = remotetask.NewMemoryContributionRelay(deps.taskRepository, module.workflowBridge, "control-plane-task-memory-contribution", deps.authorizeMemoryContributor)
	if err != nil {
		return failStartup(1, "configure Task Memory Contribution relay", err)
	}
	if err = module.taskRelay.SetEnabled(module.distillation.Enabled); err != nil {
		return failStartup(1, "configure memory contribution switch", err)
	}
	module.evidenceRelay, err = workspaceagent.NewMemoryEvidenceRelay(deps.workspaceAgentRepo, module.personal, "control-plane-workspace-memory-evidence")
	if err != nil {
		return failStartup(1, "configure Workspace Agent Memory Evidence relay", err)
	}
	module.evidenceRelay.SetMemoryEpoch(deps.projectMemory.epoch)
	module.contexts, err = workspaceagent.NewContextAssembler(module.personal)
	if err != nil {
		return failStartup(1, "open Workspace Agent ContextAssembler", err)
	}
	module.models, err = workspaceagent.NewPlatformModelResolver(deps.gatewayRegistry)
	if err != nil {
		return failStartup(1, "open Workspace Agent model policy resolver", err)
	}
	return nil
}

// readOperatorFile 读取运维配置指定的文件，例如 FUSION_MEMORY_EMBEDDING_API_KEY_FILE。
// 它保持原来的 os.ReadFile 语义，允许指向其他目录的符号链接。
var readOperatorFile = os.ReadFile

// buildWorkspaceAgentRuntime 在配置了 Agent Bot 端点时创建远程运行时，否则创建内嵌 Eino 运行时。
func buildWorkspaceAgentRuntime(life *lifecycle, endpoint, caFile string, allowInsecure bool) (agentruntime.Runtime, error) {
	if endpoint = strings.TrimSpace(endpoint); endpoint == "" {
		embedded, err := workspaceagenteino.New()
		if err != nil {
			return nil, failStartup(1, "open embedded Agent Bot Eino runtime", err)
		}
		return embedded, nil
	}
	token, err := agentbotremote.LoadTokenFile(strings.TrimSpace(os.Getenv("FUSION_AGENT_BOT_TOKEN_FILE")))
	if err != nil {
		return nil, failStartup(1, "open Agent Bot token", err)
	}
	remote, err := agentbotremote.NewClient(agentbotremote.ClientConfig{Endpoint: endpoint, Token: token, CAFile: strings.TrimSpace(caFile), AllowInsecure: allowInsecure})
	if err != nil {
		return nil, failStartup(1, "open remote Agent Bot runtime", err)
	}
	life.OnStop(discardError(remote.Close))
	return remote, nil
}

func (d memoryDeps) authorizeMemoryContributor(ctx context.Context, delivery remotetask.TaskMemoryContributionDelivery) (identity.Principal, error) {
	if d.identities == nil {
		return identity.Principal{}, personalmemory.ErrForbidden
	}
	p, err := d.identities.ResolveActivePrincipal(ctx, delivery.UserID)
	if err != nil {
		return p, err
	}
	if !validMemoryContributor(p, delivery) {
		return p, personalmemory.ErrForbidden
	}
	if err = d.identities.CanUseWorkspaceOrganization(ctx, delivery.WorkspaceID); err != nil {
		return p, err
	}
	record, err := d.taskRepository.Get(ctx, delivery.TaskID)
	if err != nil {
		return p, err
	}
	if record.Request.CreatedByUserID != p.SubjectID || record.WorkspaceID != delivery.WorkspaceID || record.Request.ProjectID != delivery.ProjectID {
		return p, personalmemory.ErrForbidden
	}
	if record.Request.FrozenAt.Before(d.projectMemory.epoch) {
		return p, remotetask.ErrMemoryBeforeEpoch
	}
	return p, nil
}

func validMemoryContributor(p identity.Principal, d remotetask.TaskMemoryContributionDelivery) bool {
	return p.SubjectID == d.UserID && !p.IsService() && p.Status == identity.UserActive && p.CanAccessWorkspace(d.WorkspaceID)
}

func startAgentMemoryLoops(life *lifecycle, ctx context.Context, pool *pgxpool.Pool, cache *memoryengine.CoreCache, eng *memoryengine.Engine) {
	life.Go("agent-memory-invalidation", func() {
		memoryengine.StartPGInvalidationListener(ctx, pool, cache, slog.Default())
	})
	life.Go("agent-memory-hygiene", func() {
		ticker := time.NewTicker(1 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				_, _ = eng.RunHygiene(ctx, 90, 100)
			}
		}
	})
}
