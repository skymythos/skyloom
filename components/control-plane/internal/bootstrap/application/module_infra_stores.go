package application

import (
	"context"
	"errors"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/integrations"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/records"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/storepg"
	"github.com/jackc/pgx/v5/pgxpool"

	serverless "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/function"
	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	skillsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/sync"
	skillworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/workspace"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/edition"
	workspaceschema "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/schema/workspace"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/taskqueue"
	customconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/custom"
	connectordefinition "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/definition"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	trackerconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/tracker"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/conversationpg"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/recovery"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/toolchain"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	modelpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/policy"
	observabilityrun "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/openapikey"
	projectknowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/project"
	sandboxcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/catalog"
	sandboxsettings "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/settings"
	developmentenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
	httptaskruntime "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/taskruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/userstate"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/webhookconfig"
)

// infra 是 Run 打开的 Postgres 连接池、仓储和基础服务。字段名与 Run 中的局部变量名相同。
type infra struct {
	postgresPool                     *pgxpool.Pool
	identityRepository               *identity.PostgresRepository
	diagnosticRoot                   string
	projectMemoryRuntime             *projectMemoryRuntime
	gatewayRegistry                  *llmgateway.Registry
	webhookConfig                    *webhookconfig.PostgresRepository
	gitRegistry                      *gitconnector.Registry
	trackerRegistry                  *trackerconnector.Registry
	capabilityMetadata               capabilityregistry.MetadataRepository
	marketplaceAssetService          *assetlibrary.Service
	skillWorkspaceRepository         skillworkspace.Repository
	skillSyncRepository              skillsync.Repository
	projectKnowledgeRepository       projectknowledge.Repository
	knowledgeBaseRepository          knowledge.Repository
	enterpriseConnectorRepository    enterpriseconnector.Repository
	customConnectorRepository        *customconnector.PostgresRepository
	memoryRepository                 *personalmemory.StoreRepository
	developmentEnvironmentRepository *developmentenvironment.PostgresRepository
	userStateService                 *userstate.Service
	modelPolicyService               *modelpolicy.Service
	connectorDefinitionService       *connectordefinition.Service
	workspaceAgentRepository         *workspaceagent.PostgresRepository
	roleAgentRepository              *collaboration.PostgresRepository
	recoveryCommands                 recovery.PostgresStore
	serverlessRepository             *serverless.PostgresRepository
	sandboxRuntimeRepository         sandboxsettings.Repository
	sandboxCatalogRepository         sandboxcatalog.Repository
	toolchainRepository              toolchain.Repository
	taskRepository                   *remotetask.PostgresRepository
	observabilityRunService          *observabilityrun.Service
	contentAccessAudit               httptaskruntime.ContentAccessAuditor
	authorizer                       edition.AuthorizerHandle
	openApiKeys                      *openapikey.Service
	secretVault                      edition.SecretVaultHandle
	conversationStore                *conversationpg.PostgresStore
}

// infraOpener 按原来的顺序打开基础设施。migrate 在生产中是 migrateForStartup；
// 一次性升级命令（skipMigrations 为 true）时它跳过全部迁移。
type infraOpener struct {
	life              *lifecycle
	skipMigrations    bool
	keyProvider       *llmgateway.AESKeyProvider
	gitServiceOptions []gitconnector.ServiceOption
	migrate           func(bool, func(context.Context) error) error
	stores            infra
}

// openInfra 打开 Postgres、项目记忆运行时和全部仓储，并按固定顺序执行迁移。
func openInfra(life *lifecycle, skipMigrations bool, keyProvider *llmgateway.AESKeyProvider) (*infra, error) {
	return newInfraOpener(life, skipMigrations, keyProvider).open()
}

func newInfraOpener(life *lifecycle, skipMigrations bool, keyProvider *llmgateway.AESKeyProvider) *infraOpener {
	gitServiceOptions := []gitconnector.ServiceOption{}
	if os.Getenv("FUSION_ALLOW_ANONYMOUS_PUBLIC_GIT") == "1" {
		gitServiceOptions = append(gitServiceOptions, gitconnector.WithAnonymousPublicRepositories())
	}
	return &infraOpener{life: life, skipMigrations: skipMigrations, keyProvider: keyProvider, gitServiceOptions: gitServiceOptions, migrate: migrateForStartup}
}

// open 依次执行全部步骤，遇到第一个失败就停止。
func (o *infraOpener) open() (*infra, error) {
	if err := runInfraSteps(o.steps()); err != nil {
		return nil, err
	}
	return &o.stores, nil
}

// steps 返回打开基础设施的步骤。步骤顺序就是原来的迁移顺序，不能调整。
func (o *infraOpener) steps() []func() error {
	return []func() error{
		o.openDatabase,
		o.openModelGateways,
		o.openAssetStores,
		o.openKnowledgeStores,
		o.openWorkspaceStores,
		o.openUserServices,
		o.openAgentStores,
		o.openExecutionStores,
		o.openTaskStores,
	}
}

func runInfraSteps(steps []func() error) error {
	for _, step := range steps {
		if err := step(); err != nil {
			return err
		}
	}
	return nil
}

func (o *infraOpener) openDatabase() error {
	databaseURL := strings.TrimSpace(os.Getenv("FUSION_DATABASE_URL"))
	if databaseURL == "" {
		return failStartup(1, "configure persistence", nil, "error", "FUSION_DATABASE_URL is required; Control Plane has no local persistence fallback")
	}
	postgresPool, identityRepository, err := identity.OpenPostgres(o.life.Context(), databaseURL)
	if err != nil {
		return failStartup(1, "open PostgreSQL identity store", err)
	}
	o.stores.postgresPool, o.stores.identityRepository = postgresPool, identityRepository
	o.life.OnStop(postgresPool.Close)
	diagnosticRoot := strings.TrimSpace(os.Getenv("FUSION_DIAGNOSTIC_ROOT"))
	if !filepath.IsAbs(diagnosticRoot) {
		return failStartup(1, "diagnostics require absolute FUSION_DIAGNOSTIC_ROOT", nil)
	}
	o.stores.diagnosticRoot = diagnosticRoot
	operations, err := records.New(o.life.Context(), postgresPool)
	if err != nil {
		return failStartup(1, "open operation records", err)
	}
	if err = storepg.EnsureSchema(o.life.Context(), postgresPool, storepg.DefaultSchema); err != nil {
		return failStartup(1, "configure native memory schema", err)
	}
	memStore, err := storepg.New(postgresPool, storepg.Config{Schema: storepg.DefaultSchema})
	if err != nil {
		return failStartup(1, "configure native memory store", err)
	}
	o.stores.projectMemoryRuntime, err = newProjectMemoryRuntime(o.life.Context(), memStore, operations, os.Getenv("FUSION_PROJECT_MEMORY_URL"), os.Getenv("FUSION_PROJECT_MEMORY_MASTER_TOKEN_FILE"), os.Getenv("FUSION_PROJECT_MEMORY_LISTEN"))
	if err != nil {
		return failStartup(1, "configure project memory runtime", err)
	}
	return nil
}

func (o *infraOpener) openModelGateways() error {
	postgresPool := o.stores.postgresPool
	vaultService, err := edition.OpenSecretVault(postgresPool, o.keyProvider, o.migrate, o.skipMigrations, func(code int, msg string, cause error) error {
		return failStartup(code, msg, cause)
	})
	if err != nil {
		return err
	}
	o.stores.secretVault = vaultService
	gatewayRepository := llmgateway.NewPostgresRepository(postgresPool)
	if err := o.migrate(o.skipMigrations, gatewayRepository.Migrate); err != nil {
		return failStartup(1, "migrate PostgreSQL LLM gateway store", err)
	}
	o.stores.gatewayRegistry = llmgateway.NewService(gatewayRepository, o.keyProvider)
	o.stores.webhookConfig = webhookconfig.NewPostgresRepository(postgresPool)
	if err := o.migrate(o.skipMigrations, o.migratePublicAddresses); err != nil {
		return failStartup(1, "migrate PostgreSQL webhook configuration store", err)
	}
	embeddingBootstrapContext, cancelEmbeddingBootstrap := context.WithTimeout(o.life.Context(), 30*time.Second)
	embeddingBootstrapped, embeddingBootstrapErr := bootstrapBuiltinEmbeddingFromEnvironment(embeddingBootstrapContext, o.stores.gatewayRegistry, os.Getenv)
	cancelEmbeddingBootstrap()
	if embeddingBootstrapErr != nil {
		return failStartup(1, "initialize built-in Embedding Gateway", embeddingBootstrapErr)
	}
	if embeddingBootstrapped {
		slog.Info("initialized built-in Embedding Gateway")
	}
	gitRepository := gitconnector.NewPostgresRepository(postgresPool)
	if err := o.migrate(o.skipMigrations, gitRepository.Migrate); err != nil {
		return failStartup(1, "migrate PostgreSQL Git connector store", err)
	}
	gitOptions := append([]gitconnector.ServiceOption{integrations.GitOAuthServiceOption(o.stores.webhookConfig.ConsolePublicBaseURL)}, o.gitServiceOptions...)
	o.stores.gitRegistry = gitconnector.NewService(gitRepository, o.keyProvider, gitOptions...)
	if err := o.openTrackerConnectorStore(); err != nil {
		return err
	}
	return nil
}

func (o *infraOpener) openAssetStores() error {
	postgresPool := o.stores.postgresPool
	capabilityRepository, err := capabilityregistry.NewPostgresRepository(postgresPool)
	if err != nil {
		return failStartup(1, "configure PostgreSQL capability registry", err)
	}
	o.stores.capabilityMetadata = capabilityRepository
	if err = o.migrate(o.skipMigrations, capabilityRepository.Migrate); err != nil {
		return failStartup(1, "migrate PostgreSQL capability registry", err)
	}
	marketplaceAssetRepository, err := assetlibrary.NewPostgresRepository(postgresPool)
	if err != nil {
		return failStartup(1, "configure PostgreSQL Marketplace asset store", err)
	}
	if err = o.migrate(o.skipMigrations, marketplaceAssetRepository.Migrate); err != nil {
		return failStartup(1, "migrate PostgreSQL Marketplace asset store", err)
	}
	if o.stores.marketplaceAssetService, err = assetlibrary.New(marketplaceAssetRepository); err != nil {
		return failStartup(1, "open Marketplace asset service", err)
	}
	if err = o.stores.marketplaceAssetService.UseBuiltinMCPPolicyStore(assetlibrary.NewPostgresBuiltinMCPPolicyStore(postgresPool)); err != nil {
		return failStartup(1, "open builtin MCP enterprise policy store", err)
	}
	if err = o.stores.marketplaceAssetService.UseMCPAssetPolicyStore(assetlibrary.NewPostgresMCPAssetPolicyStore(postgresPool)); err != nil {
		return failStartup(1, "open MCP asset policy store", err)
	}
	if err = o.stores.marketplaceAssetService.UseAgentRoleTagStore(assetlibrary.NewPostgresAgentRoleTagStore(postgresPool)); err != nil {
		return failStartup(1, "open agent role tag directory store", err)
	}
	skillDraftRepository := skillworkspace.NewPostgresRepository(postgresPool)
	if err = o.migrate(o.skipMigrations, skillDraftRepository.Migrate); err != nil {
		return failStartup(1, "migrate PostgreSQL Skill workspace", err)
	}
	o.stores.skillWorkspaceRepository = skillDraftRepository
	skillSourceRepository, err := skillsync.NewPostgresRepository(postgresPool)
	if err != nil {
		return failStartup(1, "configure PostgreSQL Skill synchronization", err)
	}
	if err = o.migrate(o.skipMigrations, skillSourceRepository.Migrate); err != nil {
		return failStartup(1, "migrate PostgreSQL Skill synchronization", err)
	}
	o.stores.skillSyncRepository = skillSourceRepository
	return nil
}

func (o *infraOpener) openKnowledgeStores() error {
	postgresPool := o.stores.postgresPool
	knowledgeRepository, err := projectknowledge.NewPostgresRepository(postgresPool)
	if err != nil {
		return failStartup(1, "configure PostgreSQL project knowledge", err)
	}
	if err = o.migrate(o.skipMigrations, knowledgeRepository.Migrate); err != nil {
		return failStartup(1, "migrate PostgreSQL project knowledge", err)
	}
	o.stores.projectKnowledgeRepository = knowledgeRepository
	knowledgeControlRepository, err := knowledge.NewPostgresRepository(postgresPool)
	if err != nil {
		return failStartup(1, "configure PostgreSQL knowledge control", err)
	}
	if err = o.migrate(o.skipMigrations, knowledgeControlRepository.Migrate); err != nil {
		return failStartup(1, "migrate PostgreSQL knowledge control", err)
	}
	o.stores.knowledgeBaseRepository = knowledgeControlRepository
	connectorRepository, err := enterpriseconnector.NewPostgresRepository(postgresPool)
	if err != nil {
		return failStartup(1, "configure PostgreSQL enterprise connector", err)
	}
	if err = o.migrate(o.skipMigrations, connectorRepository.Migrate); err != nil {
		return failStartup(1, "migrate PostgreSQL enterprise connector", err)
	}
	o.stores.enterpriseConnectorRepository = connectorRepository
	if o.stores.customConnectorRepository, err = customconnector.NewPostgresRepository(postgresPool); err != nil {
		return failStartup(1, "configure PostgreSQL custom connector", err)
	}
	if err = o.migrate(o.skipMigrations, o.stores.customConnectorRepository.Migrate); err != nil {
		return failStartup(1, "migrate PostgreSQL custom connector", err)
	}
	return nil
}

func (o *infraOpener) openWorkspaceStores() error {
	if o.stores.postgresPool == nil || o.stores.projectMemoryRuntime == nil {
		return failStartup(1, "open memory records", errors.New("PostgreSQL and project memory runtime are required"))
	}
	postgresPool := o.stores.postgresPool
	if err := o.migrate(o.skipMigrations, (taskqueue.Store{Pool: postgresPool}).Migrate); err != nil {
		return failStartup(1, "migrate work merge request cache", err)
	}
	memoryRepository, err := personalmemory.NewStoreRepository(o.stores.projectMemoryRuntime.store, o.stores.projectMemoryRuntime.records)
	if err != nil {
		return failStartup(1, "open personal memory", err)
	}
	o.stores.memoryRepository = memoryRepository
	o.stores.developmentEnvironmentRepository = developmentenvironment.NewPostgresRepository(postgresPool)
	if err = o.migrate(o.skipMigrations, o.stores.developmentEnvironmentRepository.Migrate); err != nil {
		return failStartup(1, "migrate PostgreSQL Development Environment quota store", err)
	}
	if err = o.migrate(o.skipMigrations, func(ctx context.Context) error { return workspaceschema.Migrate(ctx, postgresPool) }); err != nil {
		return failStartup(1, "migrate historical Workspace schema", err)
	}
	conversationBlobs, blobErr := openConversationBlobSink(os.LookupEnv)
	if blobErr != nil {
		return failStartup(2, "configure PostgreSQL conversation S3 blob store", blobErr)
	}
	conversationStore := conversationpg.NewPostgresStore(postgresPool, conversationBlobs)
	if err = o.migrate(o.skipMigrations, conversationStore.Migrate); err != nil {
		return failStartup(1, "migrate PostgreSQL conversation authority store", err)
	}
	o.stores.conversationStore = conversationStore
	return nil
}

func (o *infraOpener) openUserServices() error {
	postgresPool := o.stores.postgresPool
	userStateRepository, err := userstate.NewPostgresRepository(postgresPool)
	if err != nil {
		return failStartup(1, "configure user state repository", err)
	}
	if o.stores.userStateService, err = userstate.New(userStateRepository); err != nil {
		return failStartup(1, "open user state service", err)
	}
	modelPolicyRepository, err := modelpolicy.NewPostgresRepository(postgresPool)
	if err != nil {
		return failStartup(1, "configure model policy repository", err)
	}
	if o.stores.modelPolicyService, err = modelpolicy.New(modelPolicyRepository); err != nil {
		return failStartup(1, "open model policy service", err)
	}
	connectorDefinitionRepository, err := connectordefinition.NewPostgresRepository(postgresPool)
	if err != nil {
		return failStartup(1, "configure connector definition repository", err)
	}
	if o.stores.connectorDefinitionService, err = connectordefinition.New(connectorDefinitionRepository); err != nil {
		return failStartup(1, "open connector definition service", err)
	}
	return nil
}

func (o *infraOpener) migratePublicAddresses(ctx context.Context) error {
	if err := o.stores.webhookConfig.Migrate(ctx); err != nil {
		return err
	}
	// 旧部署地址只导入尚未初始化的字段；运行时一律读取数据库，不再以环境变量覆盖。
	return o.stores.webhookConfig.ImportConsolePublicBaseURL(ctx, os.Getenv("FUSION_PUBLIC_BASE_URL"))
}

type builtinEmbeddingBootstrapper interface {
	BootstrapBuiltinEmbedding(context.Context, llmgateway.BuiltinEmbeddingConfig) (bool, error)
}

func bootstrapBuiltinEmbeddingFromEnvironment(ctx context.Context, registry builtinEmbeddingBootstrapper, getenv func(string) string) (bool, error) {
	config := llmgateway.BuiltinEmbeddingConfig{
		BaseURL: strings.TrimSpace(getenv("FUSION_BUILTIN_EMBEDDING_BASE_URL")),
		APIKey:  strings.TrimSpace(getenv("FUSION_BUILTIN_EMBEDDING_API_KEY")),
	}
	if config.BaseURL == "" && config.APIKey == "" {
		return false, nil
	}
	return registry.BootstrapBuiltinEmbedding(ctx, config)
}

func startGatewayKeyManagement(life *lifecycle, parent context.Context, f foundation) {
	if f.stores.gatewayRegistry == nil {
		return
	}
	ctx, cancel := context.WithCancel(parent)
	life.GoAndWait("gateway-key-management", func() {
		f.stores.gatewayRegistry.RunKeyManagement(ctx, f.opts.SandboxInstallationID, f.stores.identityRepository, f.identity.service, warnError("gateway key management reconciliation failed"))
	})
	life.OnStop(cancel)
}
