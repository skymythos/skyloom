package application

import (
	"context"
	"errors"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/integrations"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	appknowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/knowledgesync"
	customconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/custom"
	connectordefinition "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/definition"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	projectknowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/project"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/enterprisebridge"
)

// connectorsModule 是连接器域的装配结果：企业连接器（Lark）、文档同步和自定义连接器。
type connectorsModule struct {
	enterprise        enterpriseconnector.Service
	custom            customconnector.Service
	documentSyncSched *documentsync.Scheduler
	documentSyncHTTP  integrations.DocumentSyncHTTP
	knowledgeSyncHTTP appknowledge.SyncHTTP
	knowledgeSync     *appknowledge.SyncService
	enterpriseHTTP    enterprisebridge.Handler
	larkConfigSignal  *larkConfigSignal
}

// connectorsDeps 列出连接器域依赖的前序段落产物。
type connectorsDeps struct {
	ctx            context.Context
	workspaces     appknowledge.SyncWorkspace
	git            *gitconnector.Registry
	definitions    *connectordefinition.Service
	pool           *pgxpool.Pool
	identity       *identity.Service
	enterpriseRepo enterpriseconnector.Repository
	customRepo     *customconnector.PostgresRepository
	keyProvider    *llmgateway.AESKeyProvider
	projects       projectknowledge.Service
	knowledgeBase  *knowledge.Service
	consoleBaseURL func(context.Context) (string, error)
	skipMigrations bool
}

// buildConnectors 创建企业连接器（含 Lark 引导）、文档同步调度器和自定义连接器。
func buildConnectors(deps connectorsDeps) (connectorsModule, error) {
	module := connectorsModule{documentSyncHTTP: integrations.DocumentSyncHTTP{}, enterpriseHTTP: enterprisebridge.Handler{}, larkConfigSignal: newLarkConfigSignal()}
	if deps.identity != nil && deps.enterpriseRepo != nil {
		if err := openEnterpriseConnectors(deps, &module); err != nil {
			return connectorsModule{}, err
		}
	} else if strings.TrimSpace(os.Getenv("FUSION_LARK_APP_ID")) != "" || strings.TrimSpace(os.Getenv("FUSION_LARK_APP_SECRET")) != "" {
		return connectorsModule{}, failStartup(1, "configure Lark connector", nil, "error", "PostgreSQL identity is required")
	}
	if module.enterprise != nil {
		if err := openDocumentSync(deps, &module); err != nil {
			return connectorsModule{}, err
		}
	}
	custom, err := customconnector.New(customconnector.Config{Repository: deps.customRepo, Cipher: deps.keyProvider, Exchanger: customconnector.NewHTTPExchanger(nil), ResolvePublicBaseURL: deps.consoleBaseURL})
	if err != nil {
		return connectorsModule{}, failStartup(1, "open custom connector service", err)
	}
	module.custom = custom
	return module, nil
}

// openEnterpriseConnectors 打开企业连接器服务，按环境变量引导 Lark，并创建登录挑战服务。
func openEnterpriseConnectors(deps connectorsDeps, module *connectorsModule) error {
	ctx := defaultContext(deps.ctx)
	service, err := enterpriseconnector.Open(ctx, enterpriseconnector.Config{Repository: deps.enterpriseRepo, Issuer: enterprisebridge.LoginIssuer{Identity: deps.identity, ConnectionID: "lark-primary"}, Importer: enterprisebridge.KnowledgeImporter{Projects: deps.projects, Knowledge: deps.knowledgeBase, Identities: deps.identity}, Cipher: deps.keyProvider, BindingGuard: deps.identity, TenantVerifier: enterpriseconnector.NewOfficialTenantVerifier(nil), ConfigObserver: module.larkConfigSignal, ResolveConsoleBaseURL: deps.consoleBaseURL})
	if err != nil {
		return failStartup(1, "open enterprise connector service", err)
	}
	module.enterprise = service
	if err = bootstrapLarkConnector(ctx, service, deps.consoleBaseURL); err != nil {
		return err
	}
	loginChallengeRepository, ok := deps.enterpriseRepo.(enterpriseconnector.LoginChallengeRepository)
	if !ok {
		return failStartup(1, "configure Lark login challenge", nil, "error", "enterprise connector repository does not support login challenges")
	}
	loginChallenges, challengeErr := enterpriseconnector.NewLoginChallengeService(enterpriseconnector.LoginChallengeConfig{Repository: loginChallengeRepository, OAuth: service, Cipher: deps.keyProvider})
	if challengeErr != nil {
		return failStartup(1, "configure Lark login challenge", challengeErr)
	}
	module.enterpriseHTTP = enterprisebridge.Handler{Service: service, Identity: deps.identity, LoginChallenges: loginChallenges}
	return nil
}

func larkBootstrapAddress(ctx context.Context, appID, appSecret string, resolvers []func(context.Context) (string, error)) (string, bool, error) {
	if len(resolvers) == 0 || resolvers[0] == nil {
		return strings.TrimRight(strings.TrimSpace(os.Getenv("FUSION_PUBLIC_BASE_URL")), "/"), false, nil
	}
	base, err := resolvers[0](ctx)
	if err != nil {
		return "", false, failStartup(1, "read console public address", err)
	}
	if strings.TrimSpace(base) == "" && appID != "" && appSecret != "" {
		slog.Warn("Lark connector bootstrap deferred until console address is configured")
		return "", true, nil
	}
	return base, false, nil
}

func larkBootstrapProvider() (enterpriseconnector.ProviderRegion, string, string) {
	if strings.Contains(strings.ToLower(os.Getenv("FUSION_LARK_API_BASE_URL")), "larksuite.com") || strings.Contains(strings.ToLower(os.Getenv("FUSION_LARK_AUTHORIZATION_URL")), "larksuite.com") {
		return enterpriseconnector.ProviderRegionLark, "lark", "Lark"
	}
	return enterpriseconnector.ProviderRegionFeishu, "feishu", "飞书"
}

// bootstrapLarkConnector 在环境变量配置了 Lark 应用时，向数据库写入初始连接器配置。
func bootstrapLarkConnector(ctx context.Context, service enterpriseconnector.Service, resolvers ...func(context.Context) (string, error)) error {
	appID, appSecret := strings.TrimSpace(os.Getenv("FUSION_LARK_APP_ID")), strings.TrimSpace(os.Getenv("FUSION_LARK_APP_SECRET"))
	publicBaseURL, deferred, err := larkBootstrapAddress(ctx, appID, appSecret, resolvers)
	if err != nil {
		return err
	}
	if deferred {
		return nil
	}
	// FUSION_LARK_TENANT_ID is optional: the tenant is discovered from
	// the application credentials, exactly as the Console verify command
	// does, and a configured value is only confirmed against it.
	externalTenantID := strings.TrimSpace(os.Getenv("FUSION_LARK_TENANT_ID"))
	bootstrapLark, bootstrapConfigErr := larkBootstrapConfiguration(appID, appSecret, publicBaseURL)
	if bootstrapConfigErr != nil {
		return failStartup(1, "bootstrap Lark connector", nil, "error", "app id, app secret and public base URL must be configured together")
	}
	if !bootstrapLark {
		return nil
	}
	region, providerID, providerName := larkBootstrapProvider()
	// FUSION_LARK_LONG_CONNECTION_ENABLED only seeds MessageEnabled
	// on the bootstrapped configuration; the Console owns it after
	// that and the controller below reads it from the database.
	bootstrapped, created, bootstrapErr := service.BootstrapProviderConfig(ctx, enterpriseconnector.BootstrapProviderConfigRequest{Config: enterpriseconnector.ProviderConfig{ID: providerID, Name: providerName, Region: region, AppID: appID, ExternalTenantID: externalTenantID, PublicBaseURL: publicBaseURL, LoginEnabled: true, ContentEnabled: true, MessageEnabled: envEnabled("FUSION_LARK_LONG_CONNECTION_ENABLED"), AutoProvision: envEnabled("FUSION_LARK_AUTO_PROVISION")}, AppSecret: appSecret, UpdatedBy: "environment"})
	switch {
	case errors.Is(bootstrapErr, enterpriseconnector.ErrCredentialsRejected):
		slog.Error("bootstrap Lark connector skipped: the provider rejected FUSION_LARK_APP_ID/FUSION_LARK_APP_SECRET or the discovered tenant does not match FUSION_LARK_TENANT_ID; configure the connector in the Console (企业连接) instead", "provider", providerID, "appId", appID, "error", bootstrapErr)
	case errors.Is(bootstrapErr, enterpriseconnector.ErrProviderUnavailable):
		slog.Error("bootstrap Lark connector skipped: tenant discovery could not reach the provider; the process continues and the connector can be configured or re-verified in the Console (企业连接)", "provider", providerID, "appId", appID, "error", bootstrapErr)
	case bootstrapErr != nil:
		return failStartup(1, "bootstrap Lark connector", bootstrapErr)
	case created:
		slog.Info("bootstrapped Lark connector from environment", "provider", providerID, "tenant", bootstrapped.ExternalTenantID, "messageEnabled", bootstrapped.MessageEnabled)
	}
	return nil
}

// openDocumentSync 创建文档同步仓库、协调器和调度器，并迁移同步表。
func openDocumentSync(deps connectorsDeps, module *connectorsModule) error {
	repository, err := documentsync.NewPostgresRepository(deps.pool)
	if err != nil {
		return failStartup(1, "open document sync repository", err)
	}
	if err = migrateForStartup(deps.skipMigrations, repository.Migrate); err != nil {
		return failStartup(1, "migrate document sync repository", err)
	}
	tree, err := enterpriseconnector.NewDocumentTreeProvider(module.enterprise)
	if err != nil {
		return failStartup(1, "configure Lark document tree", err)
	}
	coordinator, err := documentsync.NewCoordinator(repository, tree, tree, documentsync.CoordinatorOptions{WorkerID: "control-plane-document-sync"})
	if err != nil {
		return failStartup(1, "configure document sync coordinator", err)
	}
	syncService, syncErr := appknowledge.NewSyncService(appknowledge.SyncDeps{
		Identity:       deps.identity,
		Workspaces:     deps.workspaces,
		KnowledgeBase:  deps.knowledgeBase,
		Definitions:    deps.definitions,
		Git:            deps.git,
		Enterprise:     module.enterprise,
		EnterpriseRepo: deps.enterpriseRepo,
	}, repository, tree)
	if syncErr != nil {
		return failStartup(1, "configure knowledge synchronization", syncErr)
	}
	module.knowledgeSync = syncService
	module.knowledgeSyncHTTP = appknowledge.SyncHTTP{Service: syncService}
	module.documentSyncSched, err = documentsync.NewScheduler(repository, syncService, documentsync.SchedulerOptions{RefreshInterval: 5 * time.Second})
	if err != nil {
		return failStartup(1, "configure document sync scheduler", err)
	}
	module.documentSyncHTTP = integrations.DocumentSyncHTTP{Repository: repository, Coordinator: coordinator, Validator: tree, Projects: deps.projects, Retired: true}
	return nil
}

func envEnabled(name string) bool {
	value := strings.ToLower(strings.TrimSpace(os.Getenv(name)))
	return value == "1" || value == "true" || value == "yes"
}
