package application

import (
	"context"
	appenv "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/envbinding"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/integrations"
	"log/slog"
	"os"
	"slices"
	"strings"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	skillsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/sync"
	skillworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/workspace"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/edition"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/toolchain"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/mcpgateway"
	sandboxcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/catalog"
	sandboxsettings "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/settings"
	environmentconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/skybotcapabilities"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
	"github.com/jackc/pgx/v5/pgxpool"
)

// marketplaceDependencies 列出 Marketplace 段用到的前面段落的对象。
type marketplaceDependencies struct {
	postgresPool                *pgxpool.Pool
	sandboxRuntimeRepository    sandboxsettings.Repository
	sandboxCatalogRepository    sandboxcatalog.Repository
	toolchainRepository         toolchain.Repository
	capabilityMetadata          capabilityregistry.MetadataRepository
	skillWorkspaceRepository    skillworkspace.Repository
	skillSyncRepository         skillsync.Repository
	gitCredentials              skillsync.SyncCredentialResolver
	marketplaceAssets           *assetlibrary.Service
	workspaceAgentModels        *workspaceagent.PlatformModelResolver
	keyProvider                 environmentconfig.Cipher
	secretVault                 edition.SecretVaultHandle
	mcpPolicy                   mcpendpoint.Policy
	runnerImage                 string
	developmentEnvironmentImage string
}

// marketplaceServices 是 Marketplace 段为后续段落提供的服务。
type marketplaceServices struct {
	SandboxRuntime     *sandboxsettings.Service
	SandboxCatalog     *sandboxcatalog.Service
	Toolchain          *toolchain.Service
	CapabilityBlobs    *capabilityregistry.S3BlobStore
	CapabilityRegistry *capabilityregistry.Registry
	EnvironmentConfig  *environmentconfig.Service
	SkillWorkspace     *skillworkspace.Service
	SkillSync          *skillsync.Service
	SkybotCapabilities *skybotcapabilities.Service
}

// buildMarketplace 装配 Sandbox 运行设置、能力注册表、逻辑环境、Marketplace 和 Skill 同步。
// 升级一次性命令跳过迁移，也不启动 Skill 同步调度器。
func buildMarketplace(life *lifecycle, skipMigrations bool, deps marketplaceDependencies) (marketplaceServices, error) {
	var services marketplaceServices
	var err error
	if services.SandboxRuntime, services.SandboxCatalog, err = openSandboxRuntime(life.Context(), deps.sandboxRuntimeRepository, deps.sandboxCatalogRepository, deps.runnerImage, deps.developmentEnvironmentImage); err != nil {
		return marketplaceServices{}, err
	}
	if services.Toolchain, err = toolchain.New(deps.toolchainRepository); err != nil {
		return marketplaceServices{}, failStartup(1, "open Toolchain Catalog service", err)
	}
	if services.CapabilityBlobs, services.CapabilityRegistry, err = openCapabilityRegistry(life.Context(), deps.capabilityMetadata); err != nil {
		return marketplaceServices{}, err
	}
	environmentConfigRepository, err := openEnvironmentConfigRepository(deps.postgresPool, skipMigrations)
	if err != nil {
		return marketplaceServices{}, err
	}
	if err = configureMarketplaceAssets(deps.marketplaceAssets, services.CapabilityBlobs, services.CapabilityRegistry, deps.mcpPolicy, deps.workspaceAgentModels); err != nil {
		return marketplaceServices{}, err
	}
	if services.EnvironmentConfig, err = newEnvironmentConfigService(life.Context(), environmentConfigRepository, deps.keyProvider, deps.secretVault, deps.marketplaceAssets, services.CapabilityRegistry, skipMigrations); err != nil {
		return marketplaceServices{}, err
	}
	if services.SandboxRuntime != nil {
		services.EnvironmentConfig.SetRuntimeImageValidator(validateAgentRuntimeImage(services.SandboxRuntime))
	}
	if services.SkillWorkspace, err = skillworkspace.New(deps.skillWorkspaceRepository, services.CapabilityRegistry); err != nil {
		return marketplaceServices{}, failStartup(1, "open Skill workspace service", err)
	}
	if services.SkillSync, err = startSkillSync(life, skipMigrations, deps.skillSyncRepository, deps.gitCredentials, services.CapabilityRegistry); err != nil {
		return marketplaceServices{}, err
	}
	if services.SkybotCapabilities, err = newSkybotCapabilitiesService(deps.postgresPool, deps.marketplaceAssets, services.CapabilityRegistry, services.EnvironmentConfig, skipMigrations); err != nil {
		return marketplaceServices{}, err
	}
	return services, nil
}

func validateAgentRuntimeImage(runtime *sandboxsettings.Service) environmentconfig.RuntimeImageValidator {
	return func(ctx context.Context, imageID string) error {
		cat, err := runtime.ResolveCatalog(ctx)
		if err != nil {
			return err
		}
		for _, img := range cat.Images {
			if img.ID == imageID && img.Enabled && slices.Contains(img.Uses, "agents") {
				return nil
			}
		}
		return environmentconfig.ErrInvalid
	}
}

// openSandboxRuntime 打开 Sandbox 运行设置和 Sandbox 目录，并把目录接为运行集群来源。
func openSandboxRuntime(ctx context.Context, runtimeRepository sandboxsettings.Repository, catalogRepository sandboxcatalog.Repository, runnerImage, developmentEnvironmentImage string) (*sandboxsettings.Service, *sandboxcatalog.Service, error) {
	sandboxRuntimeService, err := sandboxsettings.New(ctx, runtimeRepository, sandboxsettings.DefaultBootstrapCatalog(runnerImage, developmentEnvironmentImage))
	if err != nil {
		return nil, nil, failStartup(1, "open Sandbox Runtime Settings", err)
	}
	sandboxCatalogService, err := sandboxcatalog.New(catalogRepository)
	if err != nil {
		return nil, nil, failStartup(1, "open Sandbox Catalog service", err)
	}
	if err = sandboxCatalogService.SetTokenKey([]byte(os.Getenv("FUSION_SANDBOX_TOKEN_KEY"))); err != nil {
		return nil, nil, failStartup(1, "configure Sandbox connection token key", err)
	}
	if err = sandboxRuntimeService.SetRuntimeClusters(runtimeClusterSource{catalog: sandboxCatalogService}); err != nil {
		return nil, nil, failStartup(1, "configure Sandbox runtime cluster catalog", err)
	}
	return sandboxRuntimeService, sandboxCatalogService, nil
}

// openCapabilityRegistry 打开 S3 能力包存储和能力注册表。S3 配置来自环境变量。
func openCapabilityRegistry(ctx context.Context, metadata capabilityregistry.MetadataRepository) (*capabilityregistry.S3BlobStore, *capabilityregistry.Registry, error) {
	capabilityBlobs, err := capabilityregistry.NewS3BlobStore(ctx, capabilityregistry.S3BlobConfig{
		Endpoint:  strings.TrimSpace(os.Getenv("FUSION_CAPABILITY_S3_ENDPOINT")),
		AccessKey: os.Getenv("FUSION_CAPABILITY_S3_ACCESS_KEY"),
		SecretKey: os.Getenv("FUSION_CAPABILITY_S3_SECRET_KEY"),
		Bucket:    os.Getenv("FUSION_CAPABILITY_S3_BUCKET"),
		Prefix:    os.Getenv("FUSION_CAPABILITY_S3_PREFIX"),
		Region:    os.Getenv("FUSION_CAPABILITY_S3_REGION"),
		Secure:    os.Getenv("FUSION_CAPABILITY_S3_SECURE") != "0",
	})
	if err != nil {
		return nil, nil, failStartup(1, "open S3 capability blob store", err)
	}
	capabilityRegistry, err := capabilityregistry.New(metadata, capabilityBlobs)
	if err != nil {
		return nil, nil, failStartup(1, "open capability registry", err)
	}
	return capabilityBlobs, capabilityRegistry, nil
}

// openEnvironmentConfigRepository 打开逻辑环境仓库，并在启动时迁移。
func openEnvironmentConfigRepository(pool *pgxpool.Pool, skipMigrations bool) (*environmentconfig.PostgresRepository, error) {
	environmentConfigRepository, err := environmentconfig.NewPostgresRepository(pool)
	if err != nil {
		return nil, failStartup(1, "configure logical environment repository", err)
	}
	if err = migrateForStartup(skipMigrations, environmentConfigRepository.Migrate); err != nil {
		return nil, failStartup(1, "migrate logical environment repository", err)
	}
	return environmentConfigRepository, nil
}

// configureMarketplaceAssets 把能力包存储、MCP 地址规则和托管角色校验接到 Marketplace。
func configureMarketplaceAssets(assets *assetlibrary.Service, blobs capabilityregistry.BlobStore, registry *capabilityregistry.Registry, policy mcpendpoint.Policy, models *workspaceagent.PlatformModelResolver) error {
	if err := assets.SetBuiltinMCPs(integrations.OfficialMCPs()); err != nil {
		return failStartup(2, "register official MCPs", err)
	}
	if err := connectMarketplace(assets, blobs, registry, policy); err != nil {
		return failStartup(2, "connect Marketplace packages", err)
	}
	if err := assets.SetAgentCapabilityValidator(managedRoleCapabilities{registry: registry, assets: assets}); err != nil {
		return failStartup(2, "configure managed Role capability validation", err)
	}
	if err := assets.SetAgentModelRecommendationValidator(managedRoleModelValidator{models: models}); err != nil {
		return failStartup(2, "configure managed Role model recommendation validation", err)
	}
	return nil
}

// newEnvironmentConfigService 创建逻辑环境服务，并接上 Marketplace 的 MCP 模板、能力解析与 Secret Vault。
func newEnvironmentConfigService(ctx context.Context, repository environmentconfig.Repository, cipher environmentconfig.Cipher, vault edition.SecretVaultHandle, assets *assetlibrary.Service, registry *capabilityregistry.Registry, skipMigrations bool) (*environmentconfig.Service, error) {
	environmentConfigService, err := environmentconfig.New(repository, cipher, appenv.ArtifactAuthorizer{Agents: assets, Capabilities: registry})
	if err != nil {
		return nil, failStartup(1, "configure logical environment service", err)
	}
	environmentConfigService.SetSecretVault(vault)
	environmentConfigService.SetMCPAssetPolicyReader(assets)
	if err = configureMarketplaceSecretStorage(ctx, assets, cipher, skipMigrations); err != nil {
		return nil, failStartup(1, "configure Marketplace OAuth secret storage", err)
	}
	if err = environmentConfigService.SetMCPTemplateSource(appenv.MarketplaceMCPTemplateSource{Assets: assets}); err != nil {
		return nil, failStartup(1, "configure Marketplace MCP template source", err)
	}
	if err = environmentConfigService.SetCapabilityResolver(appenv.EnvironmentCapabilityResolver{Assets: assets}); err != nil {
		return nil, failStartup(1, "configure environment capability resolver", err)
	}
	if base := os.Getenv("FUSION_MCP_GATEWAY_URL"); base != "" || os.Getenv("FUSION_MCP_GATEWAY_TOKEN") != "" {
		client, err := mcpgateway.New(base, os.Getenv("FUSION_MCP_GATEWAY_TOKEN"))
		if err != nil {
			return nil, failStartup(1, "configure MCP Gateway", err)
		}
		environmentConfigService.SetMCPGateway(client)
	}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("FUSION_REQUIRE_MCP_GATEWAY")), "true") {
		environmentConfigService.SetRequireMCPGateway(true)
	}
	return environmentConfigService, nil
}

// startSkillSync 创建 Skill Git 同步服务。非升级命令启动后台调度器，关闭时取消。
func startSkillSync(life *lifecycle, skipMigrations bool, repository skillsync.Repository, credentials skillsync.SyncCredentialResolver, registry capabilityregistry.Service) (*skillsync.Service, error) {
	skillGitReader, err := skillsync.NewGitCLIReader(credentials)
	if err != nil {
		return nil, failStartup(1, "open Skill Git reader", err)
	}
	skillPublisher, err := skillsync.NewRegistryPublisher(registry)
	if err != nil {
		return nil, failStartup(1, "open Skill Git publisher", err)
	}
	skillSyncCoordinator, err := skillsync.NewCoordinator(repository, skillGitReader, skillPublisher)
	if err != nil {
		return nil, failStartup(1, "open Skill synchronization coordinator", err)
	}
	skillSyncService, err := skillsync.NewService(repository, skillSyncCoordinator)
	if err != nil {
		return nil, failStartup(1, "open Skill synchronization service", err)
	}
	skillSyncScheduler, err := skillsync.NewScheduler(repository, skillSyncCoordinator, skillsync.SchedulerOptions{})
	if err != nil {
		return nil, failStartup(1, "open Skill synchronization scheduler", err)
	}
	if !skipMigrations {
		skillSyncContext, cancelSkillSync := context.WithCancel(life.Context())
		life.OnStop(cancelSkillSync)
		life.Go("skill-sync-scheduler", func() {
			if err := skillSyncScheduler.Run(skillSyncContext); err != nil {
				slog.Error("run Skill synchronization scheduler", "error", err)
			}
		})
	}
	return skillSyncService, nil
}

func configureMarketplaceSecretStorage(ctx context.Context, assets *assetlibrary.Service, cipher environmentconfig.Cipher, skipMigrations bool) error {
	if assets == nil {
		return nil
	}
	if skipMigrations {
		return assets.ConfigureSecretCipher(cipher)
	}
	return assets.SetSecretCipher(ctx, cipher)
}

// connectMarketplace 把 MCP 地址规则、能力包存储和Skill 注册表接到 Marketplace。
func connectMarketplace(marketplace *assetlibrary.Service, blobs capabilityregistry.BlobStore, registry assetlibrary.RegistrySkillSource, policy mcpendpoint.Policy) error {
	marketplace.UseMCPPolicy(policy)
	if err := marketplace.SetPackageStore(blobs); err != nil {
		return err
	}
	return marketplace.SetRegistrySkills(registry)
}

func newSkybotCapabilitiesService(pool *pgxpool.Pool, assets *assetlibrary.Service, registry *capabilityregistry.Registry, envConfig *environmentconfig.Service, skipMigrations bool) (*skybotcapabilities.Service, error) {
	var repo skybotcapabilities.Repository
	if pool != nil {
		pgRepo := skybotcapabilities.NewPostgresRepository(pool)
		if err := migrateForStartup(skipMigrations, pgRepo.Migrate); err != nil {
			return nil, failStartup(1, "migrate SkyBot capabilities repository", err)
		}
		repo = pgRepo
	} else {
		repo = skybotcapabilities.NewMemoryRepository()
	}
	cfg := skybotcapabilities.Config{Repository: repo}
	if assets != nil {
		cfg.Assets = assets
	}
	if registry != nil {
		cfg.Capabilities = registry
	}
	if envConfig != nil {
		cfg.MCPRuntime = envConfig
	}
	svc, err := skybotcapabilities.New(cfg)
	if err != nil {
		return nil, failStartup(1, "configure SkyBot capabilities service", err)
	}
	return svc, nil
}
