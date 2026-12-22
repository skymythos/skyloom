package application

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	serverless "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/function"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/edition"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/integrations"
	botschema "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/schema/bot"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	trackerconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/tracker"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/recovery"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/toolchain"
	observabilityrun "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	sandboxcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/catalog"
	sandboxsettings "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/settings"
	httptrackerconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/trackerconnector"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
)

// runtimeDirMode 是 --runtime-dir 目录的权限。纯重构保留原来的 0755，收紧权限需要单独评审。
const runtimeDirMode os.FileMode = 0o755

func (o *infraOpener) openAgentStores() error {
	postgresPool := o.stores.postgresPool
	var err error
	if o.stores.workspaceAgentRepository, err = workspaceagent.NewPostgresRepository(postgresPool); err != nil {
		return failStartup(1, "configure PostgreSQL Workspace Agent", err)
	}
	if err = o.migrate(o.skipMigrations, o.stores.workspaceAgentRepository.Migrate); err != nil {
		return failStartup(1, "migrate PostgreSQL Workspace Agent", err)
	}
	if o.stores.roleAgentRepository, err = collaboration.NewPostgresRepository(postgresPool); err != nil {
		return failStartup(1, "configure PostgreSQL Role Agent store", err)
	}
	if err = o.migrate(o.skipMigrations, o.stores.roleAgentRepository.Migrate); err != nil {
		return failStartup(1, "migrate PostgreSQL Role Agent store", err)
	}
	o.stores.recoveryCommands = recovery.PostgresStore{Pool: postgresPool}
	if err = o.migrate(o.skipMigrations, o.stores.recoveryCommands.Migrate); err != nil {
		return failStartup(2, "initialize recovery commands", err)
	}
	return nil
}

func (o *infraOpener) openExecutionStores() error {
	postgresPool := o.stores.postgresPool
	var err error
	if err = o.migrate(o.skipMigrations, func(ctx context.Context) error { return botschema.Migrate(ctx, postgresPool) }); err != nil {
		return failStartup(1, "migrate PostgreSQL Bot schema", err)
	}
	if o.stores.serverlessRepository, err = serverless.NewPostgresRepository(postgresPool); err != nil {
		return failStartup(1, "configure PostgreSQL Serverless store", err)
	}
	if err = o.migrate(o.skipMigrations, o.stores.serverlessRepository.Migrate); err != nil {
		return failStartup(1, "migrate PostgreSQL Serverless store", err)
	}
	runtimeRepository := sandboxsettings.NewPostgresRepository(postgresPool)
	if err = o.migrate(o.skipMigrations, runtimeRepository.Migrate); err != nil {
		return failStartup(1, "migrate PostgreSQL Sandbox Runtime Settings", err)
	}
	o.stores.sandboxRuntimeRepository = runtimeRepository
	catalogRepository := sandboxcatalog.NewPostgresRepository(postgresPool)
	if err = o.migrate(o.skipMigrations, catalogRepository.Migrate); err != nil {
		return failStartup(1, "migrate PostgreSQL Sandbox Catalog", err)
	}
	o.stores.sandboxCatalogRepository = catalogRepository
	toolchainStore := toolchain.NewPostgresRepository(postgresPool)
	if err = o.migrate(o.skipMigrations, toolchainStore.Migrate); err != nil {
		return failStartup(1, "migrate PostgreSQL Toolchain Catalog", err)
	}
	o.stores.toolchainRepository = toolchainStore
	return nil
}

func (o *infraOpener) openTaskStores() error {
	postgresPool := o.stores.postgresPool
	taskRepository, err := remotetask.NewPostgresRepository(postgresPool)
	if err != nil {
		return failStartup(1, "configure PostgreSQL Task orchestration", err)
	}
	o.stores.taskRepository = taskRepository
	if err = o.migrate(o.skipMigrations, taskRepository.Migrate); err != nil {
		return failStartup(1, "migrate PostgreSQL Task orchestration", err)
	}
	observabilityRunRepository, err := observabilityrun.NewPostgresRepository(postgresPool)
	if err != nil {
		return failStartup(1, "configure PostgreSQL Observability Run index", err)
	}
	if err = o.migrate(o.skipMigrations, observabilityRunRepository.Migrate); err != nil {
		return failStartup(1, "migrate PostgreSQL Observability Run index", err)
	}
	o.stores.observabilityRunService = observabilityrun.NewService(observabilityRunRepository, time.Now)
	config := observability.BackendConfigFromEnvironment(os.LookupEnv)
	if config.Kind == "greptime" || config.Kind == "greptimedb" {
		facts, factErr := observability.NewGreptimeFacts(config)
		if factErr != nil {
			return failStartup(1, "configure execution statistics", factErr)
		}
		o.stores.observabilityRunService.Facts = facts
		if err := observabilityRunRepository.MigrateFacts(o.life.Context(), facts); err != nil {
			return failStartup(1, "migrate execution statistics to GreptimeDB", err)
		}
	}
	if o.stores.contentAccessAudit, err = edition.OpenContentAccessAudit(postgresPool, o.migrate, o.skipMigrations, func(code int, msg string, cause error) error {
		return failStartup(code, msg, cause)
	}); err != nil {
		return err
	}
	if o.stores.authorizer, err = edition.OpenAuthorizer(postgresPool, o.migrate, o.skipMigrations, func(code int, msg string, cause error) error {
		return failStartup(code, msg, cause)
	}); err != nil {
		return err
	}
	return importLegacyTaskState(o.life.Context(), taskRepository)
}

// importLegacyTaskState 在配置了 FUSION_LEGACY_TASK_STATE_PATH 时导入旧的 Task 状态文件。
func importLegacyTaskState(ctx context.Context, taskRepository *remotetask.PostgresRepository) error {
	legacyPath := strings.TrimSpace(os.Getenv("FUSION_LEGACY_TASK_STATE_PATH"))
	if legacyPath == "" {
		return nil
	}
	imported, importErr := taskRepository.ImportLegacyFile(ctx, legacyPath)
	if importErr != nil {
		return failStartup(1, "import legacy Task state", importErr)
	}
	slog.Info("imported legacy Task state", "records", imported)
	return nil
}

// openTrackerConnectorStore 打开 tracker Connector 存储并注册到 infra。
//
// 迁移顺序：identity.OpenPostgres 在 openDatabase 中已执行 identity 迁移，
// tracker_credentials.user_id 的外键才能引用 users；因此本步骤必须位于
// openDatabase 之后，当前由 openModelGateways 在 Git connector 之后调用。
func (o *infraOpener) openTrackerConnectorStore() error {
	repository := trackerconnector.NewPostgresRepository(o.stores.postgresPool)
	if err := o.migrate(o.skipMigrations, repository.Migrate); err != nil {
		return failStartup(1, "migrate PostgreSQL tracker connector store", err)
	}
	o.stores.trackerRegistry = trackerconnector.NewService(repository, o.keyProvider, integrations.TrackerOAuthServiceOption(o.stores.webhookConfig.ConsolePublicBaseURL))
	return nil
}

// seedTrackerConnectorDefaults 写入内置 tracker Connector 默认定义（linear）。
// create-only 且幂等：管理员改过的定义在重启后保持 revision 不变；写入失败
// 阻断启动。registry 为 nil 代表装配测试未打开存储，此时跳过。
func seedTrackerConnectorDefaults(registry *trackerconnector.Registry, ctxArgs ...context.Context) error {
	if registry == nil {
		return nil
	}
	if err := registry.BootstrapDefaults(defaultContext(firstContext(ctxArgs))); err != nil {
		return failStartup(1, "bootstrap tracker connector", err)
	}
	return nil
}

// newTrackerConnectorHandler 构造 tracker Connector HTTP handler。registry 为
// nil 时给端口留空接口（而不是 typed-nil 指针），handler 对每个操作返回 503。
func newTrackerConnectorHandler(registry *trackerconnector.Registry, onAuthorized ...func(trackerconnector.OAuthCallbackResult)) *httptrackerconnector.Handler {
	var connectors httptrackerconnector.TrackerConnector
	if registry != nil {
		connectors = registry
	}
	cfg := httptrackerconnector.Config{Connectors: connectors}
	if len(onAuthorized) > 0 {
		cfg.OnOAuthAuthorized = onAuthorized[0]
	}
	return httptrackerconnector.New(cfg)
}

// registerTrackerConnectorRoutes 注册成员与管理员 tracker Connector API，以及
// 公开的 Jira OAuth callback。
//
// 认证中间件由调用方挂载；成员/管理员路径族精确匹配、互不遮蔽。callback 由
// Atlassian 浏览器直接跳转，不能要求会话：它的授权凭据是 state 一次性事务
// （绑定发起用户与工作区），所以必须注册在认证中间件之外。
func registerTrackerConnectorRoutes(mux *http.ServeMux, handler *httptrackerconnector.Handler, protectedHTTP func(http.Handler) http.Handler) {
	handleAll(mux, handler.Paths(), protectedHTTP(handler))
	mux.HandleFunc("GET "+httptrackerconnector.OAuthCallbackPath, handler.OAuthCallback)
}
