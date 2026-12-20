package cowork

import (
	"context"
	"fmt"
	"os"
	"strings"

	autopilotservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/autopilotim"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	memoryengine "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/engine"
	sandboxsettings "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/settings"
	environmentconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	larkplugin "github.com/SkyMythos-ai/fusion-harness/libraries/im/plugins/lark"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
)

func AutopilotMemoryRecall(enabled bool, eng *memoryengine.Engine) func(context.Context, store.ReadChain, string) string {
	if !enabled || eng == nil {
		return nil
	}
	return func(ctx context.Context, chain store.ReadChain, query string) string {
		res, err := eng.Recall(ctx, memoryengine.RecallRequest{Chain: &chain, Query: query})
		if err != nil {
			return ""
		}
		return res.PackedContext
	}
}

func ConfigureAutopilotPublication(service *autopilotservice.Service, env *environmentconfig.Service, assets *assetlibrary.Service, identity *iam.Service) error {
	downloadSigner, err := DownloadSigner(os.LookupEnv)
	if err != nil {
		return err
	}
	if downloadSigner != nil {
		service.SignSkillDownloads = downloadSigner.SignDownloads
	}
	if assets != nil {
		service.ResolvePublishedCapability = assets.ResolveCapability
		service.GetPublishedAsset = assets.GetActive
		service.GetPublishedMCPPolicy = assets.EffectiveMCPAssetPolicy
		if env != nil {
			service.ResolveAuthorizedSessionMCP = autopilotservice.NewAuthorizedSessionMCPResolver(env, assets)
			service.ValidateWorkspaceEnvironmentMCP = func(ctx context.Context, p iam.Principal, workspaceID, environmentID string, ref automation.CapabilityRef) error {
				preview, err := env.Preview(ctx, p, environmentconfig.ResolveRequest{
					ArtifactKind: environmentconfig.ArtifactMCP, ArtifactID: ref.AssetID, ArtifactVersion: ref.Version,
					TemplateVersion: ref.Version, WorkspaceID: workspaceID, EnvironmentID: environmentID,
				})
				if err != nil {
					return err
				}
				if len(preview.MissingKeys) > 0 {
					return fmt.Errorf("%w: %s", artifactruntime.ErrCredentialsRequired, strings.Join(preview.MissingKeys, ","))
				}
				return nil
			}
		}
	}
	if identity != nil {
		service.ResolveActivePrincipal = identity.ResolveActivePrincipal
	}
	return nil
}

func AutopilotEnvironmentImageResolver(envSvc *environmentconfig.Service, runtimeSvc *sandboxsettings.Service, findPinnedAgentImage func([]sandboxsettings.RuntimeImage, string) (string, string, error)) func(context.Context, string, string) (string, string, error) {
	if envSvc == nil || runtimeSvc == nil {
		return nil
	}
	sysPrincipal := iam.Principal{SubjectID: "system:autopilot", Status: iam.UserActive, PlatformRole: iam.PlatformRoleAdmin}
	return func(ctx context.Context, workspaceID, environmentID string) (string, string, error) {
		env, err := envSvc.GetEnvironment(ctx, sysPrincipal, environmentID)
		if err != nil {
			return "", "", err
		}
		if env.WorkspaceID != workspaceID || env.OwnerUserID != "" {
			return "", "", autopilotservice.ErrForbidden
		}
		imageID := strings.TrimSpace(env.RuntimeImageID)
		if imageID == "" {
			return "", "", nil
		}
		cat, err := runtimeSvc.ResolveCatalog(ctx)
		if err != nil {
			return "", "", err
		}
		return findPinnedAgentImage(cat.Images, imageID)
	}
}

type autopilotUnionIdentityResolver struct {
	identity *iam.Service
}

func (r autopilotUnionIdentityResolver) ResolvePrincipalByUnionID(ctx context.Context, provider, externalTenantID, unionID string) (iam.Principal, error) {
	if r.identity == nil {
		return iam.Principal{}, iam.ErrAuthenticationFailed
	}
	return r.identity.ResolveLinkedPrincipalByUnionID(ctx, iam.DefaultOrganizationID, provider, externalTenantID, unionID)
}

// NewAutopilotIdentityResolver 构造用于托管 IM 渠道的跨应用 union_id 身份解析器。
func NewAutopilotIdentityResolver(identity *iam.Service) autopilotim.ExternalIdentityResolver {
	if identity == nil {
		return nil
	}
	return autopilotUnionIdentityResolver{identity: identity}
}

type autopilotAuthLinkNotifier struct {
	enterprise        enterpriseconnector.Service
	consoleBaseURL    func() string
	resolveLarkDomain func(enterpriseconnector.ProviderRegion, string) string
}

func (n autopilotAuthLinkNotifier) SendAuthLinkByUnionID(ctx context.Context, _ string, expectedTenantID, unionID, text, dedupKey string) error {
	if n.enterprise == nil {
		return autopilotservice.ErrUnavailable
	}
	cfg, err := n.enterprise.ResolveMessageChannel(ctx, iam.DefaultOrganizationID)
	if err != nil {
		return err
	}
	if !cfg.MessageEnabled || strings.TrimSpace(cfg.AppID) == "" || strings.TrimSpace(cfg.AppSecret) == "" {
		return autopilotservice.ErrUnavailable
	}
	if strings.TrimSpace(cfg.ExternalTenantID) != "" && strings.TrimSpace(expectedTenantID) != "" && cfg.ExternalTenantID != expectedTenantID {
		return autopilotservice.ErrForbidden
	}
	domain := "https://open.feishu.cn"
	if n.resolveLarkDomain != nil {
		domain = n.resolveLarkDomain(cfg.Region, cfg.ID)
	}
	return larkplugin.SendDirectTextByUnionID(ctx, domain, cfg.AppID, cfg.AppSecret, unionID, text, imgateway.MessageUUID(dedupKey))
}

func (n autopilotAuthLinkNotifier) ConsoleBaseURL(context.Context) string {
	if n.consoleBaseURL == nil {
		return ""
	}
	return n.consoleBaseURL()
}

// NewAutopilotAuthLinkNotifier 构造用于向未绑定或缺少个人凭据用户私聊发送授权链接的通知器。
func NewAutopilotAuthLinkNotifier(enterprise enterpriseconnector.Service, resolveBaseURL func() string, resolveLarkDomain func(enterpriseconnector.ProviderRegion, string) string) autopilotim.AuthLinkNotifier {
	return autopilotAuthLinkNotifier{
		enterprise:        enterprise,
		consoleBaseURL:    resolveBaseURL,
		resolveLarkDomain: resolveLarkDomain,
	}
}

// AutopilotIMConfig 组装托管 Agent IM Supervisor 所需的运行配置（含跨应用身份解析与授权私聊通知器）。
func AutopilotIMConfig(svc *autopilotservice.Service, registry *imgateway.Registry, identity *iam.Service, enterprise enterpriseconnector.Service, resolveBaseURL func() string, resolveLarkDomain func(enterpriseconnector.ProviderRegion, string) string, owner string, turnTimeouts autopilotim.TurnTimeoutProvider) autopilotim.Config {
	return autopilotim.Config{
		Service:             svc,
		Registry:            registry,
		IdentityResolver:    NewAutopilotIdentityResolver(identity),
		AuthNotifier:        NewAutopilotAuthLinkNotifier(enterprise, resolveBaseURL, resolveLarkDomain),
		Owner:               owner,
		TurnTimeoutProvider: turnTimeouts,
	}
}
