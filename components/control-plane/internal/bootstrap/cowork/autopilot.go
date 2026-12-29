package cowork

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"strings"

	autopilotservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/autopilotim"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupmaterials"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	memoryengine "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/engine"
	sandboxsettings "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/settings"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	environmentconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	dingtalkplugin "github.com/SkyMythos-ai/fusion-harness/libraries/im/plugins/dingtalk"
	larkplugin "github.com/SkyMythos-ai/fusion-harness/libraries/im/plugins/lark"
	slackplugin "github.com/SkyMythos-ai/fusion-harness/libraries/im/plugins/slack"
	wecomplugin "github.com/SkyMythos-ai/fusion-harness/libraries/im/plugins/wecom"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/workspacesync"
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
		service.ResolveLegacySkill = assets.ResolveLegacySkillRef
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
			service.ResolveSkillEnvironment = buildAutopilotSkillEnvironmentResolver(env, assets)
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

type providerLoginScopeReader interface {
	ProviderLoginScope(ctx context.Context, organizationID, provider string) (externalTenantID string, loginEnabled bool)
}

type autopilotUnionIdentityResolver struct {
	identity   *iam.Service
	enterprise enterpriseconnector.Service
}

func (r autopilotUnionIdentityResolver) ResolvePrincipalByUnionID(ctx context.Context, provider, externalTenantID, unionID string) (iam.Principal, error) {
	if r.identity == nil {
		return iam.Principal{}, iam.ErrAuthenticationFailed
	}
	return r.identity.ResolveLinkedPrincipalByUnionID(ctx, iam.DefaultOrganizationID, provider, externalTenantID, unionID)
}

func (r autopilotUnionIdentityResolver) ResolvePrincipalBySubject(ctx context.Context, provider, externalTenantID, subject string) (iam.Principal, error) {
	if r.identity == nil {
		return iam.Principal{}, iam.ErrAuthenticationFailed
	}
	return r.identity.ResolveLinkedPrincipalBySubject(ctx, iam.DefaultOrganizationID, provider, externalTenantID, subject)
}

func (r autopilotUnionIdentityResolver) ResolveOrganizationProviderTenant(ctx context.Context, provider string) (string, bool, error) {
	reader, ok := r.enterprise.(providerLoginScopeReader)
	if !ok {
		return "", false, nil
	}
	tenant, loginEnabled := reader.ProviderLoginScope(ctx, iam.DefaultOrganizationID, provider)
	return tenant, loginEnabled, nil
}

// NewAutopilotIdentityResolver 构造用于托管 IM 渠道的身份解析器（支持 union_id 与 subject）。
func NewAutopilotIdentityResolver(identity *iam.Service, enterprise ...enterpriseconnector.Service) autopilotim.ExternalIdentityResolver {
	if identity == nil {
		return nil
	}
	var ent enterpriseconnector.Service
	if len(enterprise) > 0 {
		ent = enterprise[0]
	}
	return autopilotUnionIdentityResolver{identity: identity, enterprise: ent}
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

func (n autopilotAuthLinkNotifier) SendAuthLinkBySubject(ctx context.Context, provider, expectedTenantID, subject, text, _ string) error {
	if n.enterprise == nil {
		return autopilotservice.ErrUnavailable
	}
	cfg, err := n.enterprise.ResolveMessageChannel(ctx, iam.DefaultOrganizationID)
	if err != nil {
		return err
	}
	targetProvider := strings.ToLower(strings.TrimSpace(provider))
	if !cfg.MessageEnabled || !strings.EqualFold(strings.TrimSpace(cfg.ID), targetProvider) {
		return autopilotservice.ErrUnavailable
	}
	if authTenantMismatch(cfg.ExternalTenantID, expectedTenantID) {
		return autopilotservice.ErrForbidden
	}
	return sendSubjectAuthLink(ctx, targetProvider, cfg, subject, text)
}

func authTenantMismatch(configured, expected string) bool {
	c, e := strings.TrimSpace(configured), strings.TrimSpace(expected)
	return c != "" && e != "" && c != e
}

func sendSubjectAuthLink(ctx context.Context, provider string, cfg enterpriseconnector.MessageChannelConfig, subject, text string) error {
	switch provider {
	case "slack":
		return slackplugin.SendDirectTextByUserID(ctx, cfg.BotToken, subject, text)
	case "dingtalk":
		return dingtalkplugin.SendDirectMarkdownByUserID(ctx, cfg.AppID, cfg.AppSecret, cfg.RobotCode, subject, "SkyMythos 账号绑定", text)
	case "wecom":
		return wecomplugin.SendAppDirectMarkdownByUserID(ctx, cfg.ExternalTenantID, cfg.AppID, cfg.AppSecret, subject, text)
	default:
		return autopilotservice.ErrUnavailable
	}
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

func NewAutopilotAttachmentDownloader(svc *autopilotservice.Service, enterprise enterpriseconnector.Service, resolveLarkDomain func(enterpriseconnector.ProviderRegion, string) string) autopilotim.AttachmentDownloader {
	return func(ctx context.Context, conn autopilotservice.IMConnection, ev imgateway.InboundEvent, att gc.Attachment) ([]byte, error) {
		return downloadAutopilotAttachment(ctx, svc, enterprise, resolveLarkDomain, conn, ev, att)
	}
}

func downloadAutopilotAttachment(ctx context.Context, svc *autopilotservice.Service, enterprise enterpriseconnector.Service, resolveLarkDomain func(enterpriseconnector.ProviderRegion, string) string, conn autopilotservice.IMConnection, ev imgateway.InboundEvent, att gc.Attachment) ([]byte, error) {
	switch strings.ToLower(strings.TrimSpace(conn.Provider)) {
	case "feishu", "lark":
		cfg, err := resolveAutopilotLarkDownloadConfig(ctx, svc, enterprise, resolveLarkDomain, conn)
		if err != nil {
			return nil, err
		}
		return larkplugin.DownloadMessageResource(ctx, cfg, att)
	case "slack":
		return downloadSlackConnectionAttachment(ctx, svc, conn, ev.ExternalChatID, att)
	case "dingtalk":
		return downloadDingTalkConnectionAttachment(ctx, svc, conn, att)
	case "wecom":
		return wecomplugin.DownloadMessageResource(ctx, strings.TrimSpace(conn.ExternalBotID), att)
	default:
		return nil, autopilotservice.ErrUnavailable
	}
}

func downloadSlackConnectionAttachment(ctx context.Context, svc *autopilotservice.Service, conn autopilotservice.IMConnection, chatID string, att gc.Attachment) ([]byte, error) {
	if svc == nil {
		return nil, autopilotservice.ErrUnavailable
	}
	creds, err := svc.DecryptIMCredentials(ctx, conn)
	if err != nil {
		return nil, err
	}
	return slackplugin.DownloadMessageResource(ctx, strings.TrimSpace(creds["botToken"]), chatID, att)
}

func downloadDingTalkConnectionAttachment(ctx context.Context, svc *autopilotservice.Service, conn autopilotservice.IMConnection, att gc.Attachment) ([]byte, error) {
	if svc == nil {
		return nil, autopilotservice.ErrUnavailable
	}
	creds, err := svc.DecryptIMCredentials(ctx, conn)
	if err != nil {
		return nil, err
	}
	return dingtalkplugin.DownloadMessageResource(ctx, strings.TrimSpace(creds["appKey"]), strings.TrimSpace(creds["appSecret"]), strings.TrimSpace(creds["robotCode"]), att)
}

func firstNonEmptyValue(values ...string) string {
	for _, v := range values {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

// InspectGroupMaterialSource 按渠道校验并返回群材料附件的可追溯来源标识。
func InspectGroupMaterialSource(ctx context.Context, provider, appID, appSecret, botToken, robotCode, domain, externalGroupID string, att gc.Attachment) (string, error) {
	var link string
	var err error
	switch {
	case provider == "slack":
		link, err = slackplugin.MessageResourceSource(ctx, botToken, externalGroupID, att)
	case imgateway.IsLarkProvider(provider):
		link, err = larkplugin.MessageResourceSource(ctx, larkplugin.SDKConfig{AppID: appID, AppSecret: appSecret, Domain: domain}, externalGroupID, att)
	case provider == "dingtalk":
		if strings.TrimSpace(att.ResourceKey) == "" || strings.TrimSpace(firstNonEmptyValue(robotCode, appID)) == "" {
			return "", groupmaterials.ErrSourceUnavailable
		}
		return "dingtalk://resource/" + strings.TrimSpace(att.ResourceKey), nil
	case provider == "wecom":
		if strings.TrimSpace(att.ResourceKey) == "" {
			return "", groupmaterials.ErrSourceUnavailable
		}
		return "wecom://resource/" + strings.TrimSpace(att.ResourceKey), nil
	default:
		return "", groupmaterials.ErrSourceUnavailable
	}
	return link, mapGroupMaterialError(err)
}

// DownloadGroupMaterial 按渠道拉取群材料附件并映射统一错误码。
func DownloadGroupMaterial(ctx context.Context, provider, appID, appSecret, botToken, robotCode, domain, externalGroupID string, att gc.Attachment) ([]byte, error) {
	var body []byte
	var err error
	switch {
	case provider == "slack":
		body, err = slackplugin.DownloadMessageResource(ctx, botToken, externalGroupID, att)
	case imgateway.IsLarkProvider(provider):
		body, err = larkplugin.DownloadMessageResource(ctx, larkplugin.SDKConfig{AppID: appID, AppSecret: appSecret, Domain: domain}, att)
	case provider == "dingtalk":
		body, err = dingtalkplugin.DownloadMessageResource(ctx, appID, appSecret, firstNonEmptyValue(robotCode, appID), att)
	case provider == "wecom":
		body, err = wecomplugin.DownloadMessageResource(ctx, appID, att)
	default:
		return nil, groupmaterials.ErrSourceUnavailable
	}
	return body, mapGroupMaterialError(err)
}

func mapGroupMaterialError(err error) error {
	switch {
	case errors.Is(err, slackplugin.ErrResourceLimit),
		errors.Is(err, larkplugin.ErrResourceLimit),
		errors.Is(err, dingtalkplugin.ErrResourceLimit),
		errors.Is(err, wecomplugin.ErrResourceLimit):
		return groupmaterials.ErrLimit
	case errors.Is(err, slackplugin.ErrResourceAccess),
		errors.Is(err, slackplugin.ErrResourceUnavailable),
		errors.Is(err, larkplugin.ErrResourceAccess),
		errors.Is(err, dingtalkplugin.ErrResourceAccess),
		errors.Is(err, dingtalkplugin.ErrResourceUnavailable),
		errors.Is(err, wecomplugin.ErrResourceAccess),
		errors.Is(err, wecomplugin.ErrResourceUnavailable):
		return groupmaterials.ErrSourceUnavailable
	default:
		return err
	}
}

// NewAutopilotSessionFileReader 构造读取 Managed Agent 会话工作区/产物文件的只读适配器。
func NewAutopilotSessionFileReader(orch *managed.Orchestrator, pool *e2bpool.Pool) autopilotim.SessionFileReader {
	if orch == nil {
		return nil
	}
	return func(ctx context.Context, workspaceID, runID, relPath string) ([]byte, error) {
		cleanRel, err := workspacesync.CleanRelativePath(relPath)
		if err != nil {
			return nil, err
		}
		rec, err := orch.GetRun(ctx, workspaceID, runID)
		if err != nil {
			return nil, err
		}
		if rec.WorkspaceID != workspaceID {
			return nil, autopilotservice.ErrForbidden
		}
		if data, ok := readSandboxWorkspaceFile(ctx, pool, rec, cleanRel); ok {
			return data, nil
		}
		if rec.Spec.WorkspaceScope == nil {
			return nil, autopilotservice.ErrUnavailable
		}
		return orch.ReadWorkspaceFileFromS3(ctx, *rec.Spec.WorkspaceScope, workspacesync.LayerArtifacts, cleanRel)
	}
}

func readSandboxWorkspaceFile(ctx context.Context, pool *e2bpool.Pool, rec managed.RunRecord, cleanRel string) ([]byte, bool) {
	if pool == nil || strings.TrimSpace(rec.SandboxID) == "" {
		return nil, false
	}
	client, _, err := pool.Client(rec.ClusterID)
	if err != nil {
		return nil, false
	}
	target := pool.ResolveEnvdTarget(ctx, rec.ClusterID, rec.SandboxID)
	data, err := client.ReadFile(ctx, target, path.Join(managed.WorkspaceRootForSpec(rec.Spec), cleanRel), "user")
	if err != nil {
		return nil, false
	}
	return data, true
}

func resolveAutopilotLarkDownloadConfig(ctx context.Context, svc *autopilotservice.Service, enterprise enterpriseconnector.Service, resolveLarkDomain func(enterpriseconnector.ProviderRegion, string) string, conn autopilotservice.IMConnection) (larkplugin.SDKConfig, error) {
	if strings.HasPrefix(conn.ID, "platform-group:") {
		return resolvePlatformGroupLarkDownloadConfig(ctx, enterprise, resolveLarkDomain, conn)
	}
	return resolveDedicatedBotLarkDownloadConfig(ctx, svc, resolveLarkDomain, conn)
}

func resolvePlatformGroupLarkDownloadConfig(ctx context.Context, enterprise enterpriseconnector.Service, resolveLarkDomain func(enterpriseconnector.ProviderRegion, string) string, conn autopilotservice.IMConnection) (larkplugin.SDKConfig, error) {
	if enterprise == nil {
		return larkplugin.SDKConfig{}, autopilotservice.ErrUnavailable
	}
	ch, err := enterprise.ResolveMessageChannel(ctx, iam.DefaultOrganizationID)
	if err != nil || !ch.MessageEnabled || strings.TrimSpace(ch.AppID) == "" || strings.TrimSpace(ch.AppSecret) == "" {
		return larkplugin.SDKConfig{}, autopilotservice.ErrUnavailable
	}
	if strings.TrimSpace(ch.ExternalTenantID) != "" && strings.TrimSpace(conn.ExternalScope) != "" && ch.ExternalTenantID != conn.ExternalScope {
		return larkplugin.SDKConfig{}, autopilotservice.ErrForbidden
	}
	return larkplugin.SDKConfig{AppID: ch.AppID, AppSecret: ch.AppSecret, Domain: larkDomainForProvider(ch.Region, ch.ID, resolveLarkDomain)}, nil
}

func resolveDedicatedBotLarkDownloadConfig(ctx context.Context, svc *autopilotservice.Service, resolveLarkDomain func(enterpriseconnector.ProviderRegion, string) string, conn autopilotservice.IMConnection) (larkplugin.SDKConfig, error) {
	if svc == nil {
		return larkplugin.SDKConfig{}, autopilotservice.ErrUnavailable
	}
	creds, err := svc.DecryptIMCredentials(ctx, conn)
	if err != nil {
		return larkplugin.SDKConfig{}, err
	}
	appID, appSecret := strings.TrimSpace(creds["appId"]), strings.TrimSpace(creds["appSecret"])
	if appID == "" || appSecret == "" {
		return larkplugin.SDKConfig{}, autopilotservice.ErrUnavailable
	}
	return larkplugin.SDKConfig{AppID: appID, AppSecret: appSecret, Domain: larkDomainForProvider("", conn.Provider, resolveLarkDomain)}, nil
}

func larkDomainForProvider(region enterpriseconnector.ProviderRegion, provider string, resolve func(enterpriseconnector.ProviderRegion, string) string) string {
	if resolve != nil {
		if domain := strings.TrimSpace(resolve(region, provider)); domain != "" {
			return domain
		}
	}
	if strings.EqualFold(strings.TrimSpace(provider), "lark") {
		return "https://open.larksuite.com"
	}
	return "https://open.feishu.cn"
}

func AutopilotIMConfig(svc *autopilotservice.Service, registry *imgateway.Registry, identity *iam.Service, enterprise enterpriseconnector.Service, resolveBaseURL func() string, resolveLarkDomain func(enterpriseconnector.ProviderRegion, string) string, owner string, turnTimeouts autopilotim.TurnTimeoutProvider, fileReaders ...autopilotim.SessionFileReader) autopilotim.Config {
	var fileReader autopilotim.SessionFileReader
	if len(fileReaders) > 0 {
		fileReader = fileReaders[0]
	}
	return autopilotim.Config{
		Service:              svc,
		Registry:             registry,
		IdentityResolver:     NewAutopilotIdentityResolver(identity, enterprise),
		AuthNotifier:         NewAutopilotAuthLinkNotifier(enterprise, resolveBaseURL, resolveLarkDomain),
		AttachmentDownloader: NewAutopilotAttachmentDownloader(svc, enterprise, resolveLarkDomain),
		SessionFileReader:    fileReader,
		Owner:                owner,
		TurnTimeoutProvider:  turnTimeouts,
	}
}
