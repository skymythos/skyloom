package application

import (
	"context"
	"log/slog"
	"os"

	appenv "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/envbinding"

	sandboxsettings "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/settings"
	developmentenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
	developmentagentcli "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development/agentcli"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentcli"
	sandboxruntime "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

// openDevelopmentEnvironment 创建个人开发环境服务。开发环境镜像可以与 Runner 镜像相同：两者共用 fusion-runtime，分开配置只为分开发布。
func openDevelopmentEnvironment(in executionInputs, broker sandboxruntime.SecretLeaseBroker, sandboxes executionSandboxes) (*developmentenvironment.Service, error) {
	developmentAgentCLIProvisioner, provisionerErr := developmentagentcli.New(developmentagentcli.Config{
		Profiles: in.gatewayRegistry, Adapters: agentcli.DefaultRegistry(), Leases: broker,
		ProxyBaseURL: "http://" + resolveExecutionEndpoints(in.opts).taskProxyAddress,
		TokenKey:     []byte(os.Getenv("FUSION_SANDBOX_TOKEN_KEY")),
	})
	if provisionerErr != nil {
		return nil, failStartup(2, "configure Development Agent CLI provisioner", provisionerErr)
	}
	service, err := developmentenvironment.New(developmentEnvironmentConfig(in, broker, sandboxes, developmentAgentCLIProvisioner))
	if err != nil {
		return nil, failStartup(2, "configure development environment service", err)
	}
	return service, nil
}

// developmentEnvironmentConfig 返回个人开发环境服务的配置。
func developmentEnvironmentConfig(in executionInputs, broker sandboxruntime.SecretLeaseBroker, sandboxes executionSandboxes, provisioner *developmentagentcli.Compiler) developmentenvironment.Config {
	developmentCatalogResolver := func(ctx context.Context, imageID, sizeID string) (sandboxsettings.DevelopmentSelection, error) {
		return resolveDevelopmentCatalog(ctx, imageID, sizeID, sandboxes.developmentMountedID, in.sandboxRuntimeService.ResolveDevelopment, in.sandboxRuntimeService.RequireRunnableDevelopmentCluster)
	}
	var onSandboxPaused func(context.Context, string)
	if in.secretVault != nil {
		vault := in.secretVault
		onSandboxPaused = func(ctx context.Context, sandboxID string) {
			vault.RevokeSandboxLeasesCtx(ctx, sandboxID)
		}
	}
	return developmentenvironment.Config{
		Diagnostics:    in.diagnostics,
		DaemonTokenKey: []byte(os.Getenv("FUSION_SANDBOX_TOKEN_KEY")),
		Provider:       sandboxes.developmentAdapter, EnvironmentRepository: in.developmentEnvironmentRepository,
		SecretLeases:          broker,
		ProjectMemoryEndpoint: in.projectMemoryEndpoint, ProjectMemoryToken: in.projectMemoryToken,
		AgentCLIProvisioner:          provisioner,
		OnSandboxPaused:              onSandboxPaused,
		ResolveArtifactConfiguration: in.environmentConfigService.ResolveRuntime,
		ResolveResourceCatalog:       in.sandboxRuntimeService.ResolveCatalog,
		ResolveArtifactInstallation:  newArtifactInstallationResolver(in.environmentConfigService, appenv.ArtifactAuthorizer{Agents: in.marketplaceAssetService, Capabilities: in.capabilityRegistry}, in.capabilityRegistry),
		ManagedServiceObserver:       logManagedServiceHealth,
		InstallationID:               sandboxruntime.InstallationID(in.opts.SandboxInstallationID), Image: in.opts.DevelopmentEnvironmentImage, ResolveDevelopment: developmentCatalogResolver, MountedInstanceID: sandboxes.developmentMountedID, ReserveResources: in.sandboxCatalogService.RecordReservation, ReleaseResources: in.sandboxCatalogService.ReleaseReservation,
		DefaultIdleTimeoutMinutes: in.opts.DevelopmentEnvironmentIdleDefault, MinimumIdleTimeoutMinutes: in.opts.DevelopmentEnvironmentIdleMinimum, MaximumIdleTimeoutMinutes: in.opts.DevelopmentEnvironmentIdleMaximum,
	}
}

func logManagedServiceHealth(event developmentenvironment.ManagedServiceHealthEvent) {
	slog.Info("personal Development Environment managed service health changed", "environment_id", event.EnvironmentID, "service_id", event.ServiceID, "state", event.State, "code", event.Code, "checked_at", event.CheckedAt)
}
