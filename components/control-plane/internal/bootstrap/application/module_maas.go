package application

import (
	"context"
	"os"
	"strconv"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/localconnector"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/maasintegration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/skybotpersonal"
)

// configureMaaS 装配可选 MaaS，选择和对账记录与平台账号共用持久库。
// 禁用时只提供状态读取；启用但缺少持久库或配置无效时返回启动错误，不能降级成内存发钥。
func (f *foundation) configureMaaS(skipMigrations bool) error {
	config, err := maasintegration.ConfigFromEnv()
	if err != nil {
		return failStartup(1, "configure optional MaaS integration", err)
	}
	var store *maasintegration.PostgresStore
	if f.stores.postgresPool != nil {
		store = maasintegration.NewPostgresStore(f.stores.postgresPool)
		if !skipMigrations {
			ctx, cancel := context.WithTimeout(f.life.Context(), 30*time.Second)
			defer cancel()
			if err := store.Migrate(ctx); err != nil {
				return failStartup(1, "migrate optional MaaS integration", err)
			}
		}
	}
	f.maas, err = maasintegration.NewService(config, store, f.stores.identityRepository, f.identity.service, f.stores.gatewayRegistry)
	if err != nil {
		return failStartup(1, "build optional MaaS integration", err)
	}
	return nil
}

// startMaaSBackground 使用服务生命周期监督对账；先取消再等待，保证数据库关闭前任务退出。
func startMaaSBackground(life *lifecycle, parent context.Context, service *maasintegration.Service) {
	if service == nil {
		return
	}
	ctx, cancel := context.WithCancel(parent)
	life.GoAndWait("maas-member-reconciliation", func() {
		service.Run(ctx, 5*time.Second, warnError("optional MaaS reconciliation failed"))
	})
	life.OnStop(cancel)
}

func (f *foundation) configureLocalConnector(skipMigrations bool) error {
	if skipMigrations || f.stores.postgresPool == nil {
		return nil
	}
	repo := localconnector.NewPostgresRepository(f.stores.postgresPool)
	ctx, cancel := context.WithTimeout(f.life.Context(), 30*time.Second)
	defer cancel()
	if err := repo.Migrate(ctx); err != nil {
		return failStartup(1, "migrate SkyBot local connector", err)
	}
	f.localConnector = localconnector.NewService(repo, localconnector.NewHub(), nil)
	f.localConnectorInternalToken = os.Getenv("FUSION_LOCAL_CONNECTOR_INTERNAL_TOKEN")
	return nil
}

// configureSkybotPersonal 保留本机订阅试点的设备、历史队列和已受理任务的回执。
func (f *foundation) configureSkybotPersonal(skipMigrations bool) error {
	if skipMigrations || f.stores.postgresPool == nil || f.identity.service == nil {
		return nil
	}
	// 旧开关仅在首次升级创建设置时作为初始值。
	enabled := false
	if raw := os.Getenv("FUSION_SKYBOT_PERSONAL_RUNNER_ENABLED"); raw != "" {
		enabled, _ = strconv.ParseBool(raw)
	}
	service := skybotpersonal.OpenRetiredStore(f.stores.postgresPool)
	ctx, cancel := context.WithTimeout(f.life.Context(), 30*time.Second)
	defer cancel()
	if err := service.Migrate(ctx, enabled); err != nil {
		return failStartup(1, "migrate SkyBot personal runner", err)
	}
	f.skybotPersonal = service
	return nil
}

func (f *foundation) configureWorkspaceSettings() error {
	if err := f.stores.modelPolicyService.SetCatalog(f.stores.gatewayRegistry); err != nil {
		return failStartup(1, "configure workspace model catalog", err)
	}
	if err := f.stores.gatewayRegistry.SetWorkspaceDefaults(f.stores.modelPolicyService); err != nil {
		return failStartup(1, "configure workspace model defaults", err)
	}
	if err := f.stores.gitRegistry.SetCredentialAuthority(f.identity.service); err != nil {
		return failStartup(1, "configure Git credential authority", err)
	}
	if err := f.stores.gatewayRegistry.SetCredentialAuthority(f.identity.service); err != nil {
		return failStartup(1, "configure model credential authority", err)
	}
	return nil
}
