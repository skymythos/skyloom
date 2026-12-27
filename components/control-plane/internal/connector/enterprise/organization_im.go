package enterpriseconnector

import (
	"context"
	"errors"
	"net/url"
	"path"
	"strings"
)

// effectiveIMScopeKey 计算“组织当前生效的接入语义”键，是接入代次是否递增的唯一依据。
//
// 原因：代次要在 provider / region / 外部范围变化时递增，而不是随每次配置保存
// 递增；展示改名、启停开关不属于接入语义。键只由激活的提供方及其配置决定：
//   - 无策略或未激活提供方 → ""；
//   - 激活了但配置缺失 → "missing:<provider>"（失效也要推进代次，避免旧绑定在
//     配置补回后复活）；
//   - 否则 "<provider>|<region>|<externalTenant>"。
//
// 键相同不代表代次可复用：代次是仓储中的单调计数器，键只用来判断是否需要 +1，
// 所以 A→B→A 会得到 3 个不同代次。
func EffectiveIMScopeKey(policy *OrganizationIMPolicy, config *ProviderConfigRecord) string {
	return effectiveIMScopeKey(policy, config)
}

func providerConfigKey(organizationID, provider string) string {
	return organizationID + "\x00" + normalizeProvider(provider)
}

func effectiveIMScopeKey(policy *OrganizationIMPolicy, config *providerConfigRecord) string {
	if policy == nil || strings.TrimSpace(policy.ActiveProvider) == "" {
		return ""
	}
	if config == nil {
		return "missing:" + policy.ActiveProvider
	}
	return strings.Join([]string{config.Config.ID, string(config.Config.Region), strings.TrimSpace(config.Config.ExternalTenantID)}, "|")
}

func (s *service) ListProviderStatuses(ctx context.Context, organizationID string) []ProviderStatus {
	organizationID = normalizeOrganizationID(organizationID)
	if s.bindingGuard != nil && s.bindingGuard.CanUseOrganization(ctx, organizationID) != nil {
		return disabledProviderStatuses(organizationID)
	}
	policy, _ := s.repository.GetOrganizationIMPolicy(ctx, organizationID)
	s.providerMu.RLock()
	defer s.providerMu.RUnlock()
	statuses := []ProviderStatus{}
	for _, descriptor := range supportedProviderDescriptors {
		runtime, ok := s.providers[providerConfigKey(organizationID, descriptor.id)]
		statuses = append(statuses, buildProviderStatus(organizationID, descriptor, policy, runtime, ok))
	}
	return statuses
}

func buildProviderStatus(organizationID string, descriptor struct{ id, name string }, policy OrganizationIMPolicy, runtime providerRuntime, ok bool) ProviderStatus {
	status := ProviderStatus{OrganizationID: organizationID, ID: descriptor.id, Name: descriptor.name, Active: policy.ActiveProvider == descriptor.id, Capabilities: CapabilitiesForProvider(descriptor.id)}
	if !ok {
		return status
	}
	status.LoginEnabled = status.Active && runtime.provider != nil && runtime.loginEnabled
	status.ContentGrantEnabled = runtime.provider != nil && runtime.contentEnabled
	// 消息通道与 SSO 活跃提供方相互独立：群绑定只需要消息长连接，
	// 组织可以只开 IM Bot 而不接管登录。
	status.MessageEnabled = runtime.messageEnabled
	imChannelEnabled := allowsCredentialFreeIMActivation(descriptor.id) && status.Active && !policy.Disabled
	status.Enabled = status.LoginEnabled || status.ContentGrantEnabled || status.MessageEnabled || imChannelEnabled
	return status
}

func disabledProviderStatuses(organizationID string) []ProviderStatus {
	statuses := make([]ProviderStatus, 0, len(supportedProviderDescriptors))
	for _, descriptor := range supportedProviderDescriptors {
		statuses = append(statuses, ProviderStatus{OrganizationID: organizationID, ID: descriptor.id, Name: descriptor.name, Capabilities: CapabilitiesForProvider(descriptor.id)})
	}
	return statuses
}

func validConsoleOrigin(raw string) bool {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	u, err := url.Parse(trimmed)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	if u.Path == "" {
		return true
	}
	if strings.Contains(u.Path, "..") || strings.Contains(u.Path, "\\") || strings.Contains(u.Path, "//") {
		return false
	}
	return path.Clean(u.Path) == u.Path
}

func (s *service) consoleProviderConfig(ctx context.Context, value ProviderConfig) (ProviderConfig, error) {
	if s.consoleBaseURL == nil {
		return providerCallbacks(value), nil
	}
	base, err := s.consoleBaseURL(ctx)
	if err != nil {
		return ProviderConfig{}, err
	}
	value.PublicBaseURL = strings.TrimRight(strings.TrimSpace(base), "/")
	if value.PublicBaseURL == "" {
		value.LoginCallbackURL = ""
		return value, nil
	}
	if !validConsoleOrigin(value.PublicBaseURL) {
		return ProviderConfig{}, ErrInvalid
	}
	return providerCallbacks(value), nil
}

// ProjectConsoleAddress 为尚未保存的企业连接器投影平台地址。
func (s *service) ProjectConsoleAddress(ctx context.Context, value ProviderConfig) (ProviderConfig, error) {
	return s.consoleProviderConfig(ctx, value)
}

func (s *service) ListProviderConfigs(ctx context.Context, principal Principal, organizationID string) ([]ProviderConfig, error) {
	organizationID = normalizeOrganizationID(organizationID)
	if !principal.CanAdminOrganization(organizationID) || strings.TrimSpace(principal.SubjectID) == "" {
		return nil, ErrForbidden
	}
	records, err := s.repository.ListProviderConfigs(ctx, organizationID)
	if err != nil {
		return nil, err
	}
	values := make([]ProviderConfig, 0, len(records))
	policy, _ := s.repository.GetOrganizationIMPolicy(ctx, organizationID)
	for _, record := range records {
		if !CapabilitiesForProvider(record.Config.ID).OrganizationIM {
			continue
		}
		value, err := s.consoleProviderConfig(ctx, s.decorateProviderConfig(ctx, record))
		if err != nil {
			return nil, err
		}
		value.Active = policy.ActiveProvider == value.ID
		value.PolicyRevision = policy.Revision
		values = append(values, value)
	}
	return values, nil
}

func (s *service) SaveProviderConfig(ctx context.Context, principal Principal, request SaveProviderConfigRequest) (ProviderConfig, error) {
	request.Config.OrganizationID = normalizeOrganizationID(request.Config.OrganizationID)
	if !s.canManageProvider(ctx, principal, request.Config.OrganizationID) {
		return ProviderConfig{}, ErrForbidden
	}
	config, err := s.prepareSavedProviderConfig(ctx, principal, request)
	if err != nil {
		return ProviderConfig{}, err
	}
	bundle, secretUpdate, err := s.resolveProviderSecretBundle(ctx, config.OrganizationID, config.ID, request)
	if err != nil {
		return ProviderConfig{}, err
	}
	if configNeedsSecret(config) && bundle.isEmpty() {
		return ProviderConfig{}, ErrSecretUnavailable
	}
	if configNeedsOAuthSecret(config) && bundle.AppSecret == "" {
		return ProviderConfig{}, ErrSecretUnavailable
	}
	secretSupplied := request.AppSecret != nil || request.BotToken != nil || request.AppToken != nil || request.SigningSecret != nil || request.BotSecret != nil
	return s.persistProviderConfig(ctx, config, bundle, secretSupplied, secretUpdate, request.ExpectedRevision)
}

func (s *service) prepareSavedProviderConfig(ctx context.Context, principal Principal, request SaveProviderConfigRequest) (ProviderConfig, error) {
	configInput, err := s.consoleProviderConfig(ctx, request.Config)
	if err != nil {
		return ProviderConfig{}, err
	}
	config, err := canonicalProviderConfig(configInput)
	if err != nil {
		return ProviderConfig{}, err
	}
	if request.LarkCLIUnchanged && request.ExpectedRevision != 0 {
		current, getErr := s.repository.GetProviderConfig(ctx, config.OrganizationID, config.ID)
		if getErr != nil {
			return ProviderConfig{}, getErr
		}
		config.LarkCLIEnabled = current.Config.LarkCLIEnabled
	}
	config.UpdatedBy, config.UpdatedAt = principal.SubjectID, s.now()
	return config, nil
}

type imApplicationClaimChecker interface {
	CheckIMApplicationClaim(ctx context.Context, organizationID, providerID, appID string) error
}

func (s *service) persistProviderConfig(ctx context.Context, config ProviderConfig, bundle providerSecretBundle, secretSupplied bool, secretUpdate *tokenEnvelope, expectedRevision uint64) (ProviderConfig, error) {
	var err error
	if err = s.checkProviderIMClaims(ctx, config, bundle); err != nil {
		return ProviderConfig{}, err
	}
	if config, err = s.discoverTenant(ctx, config, bundle.AppSecret, secretSupplied); err != nil {
		return ProviderConfig{}, err
	}
	if err = validateMessageChannelBundle(config, bundle); err != nil {
		return ProviderConfig{}, err
	}
	if err = validateProviderCapabilities(config); err != nil {
		return ProviderConfig{}, err
	}
	if err = s.ensureSingleMessageChannel(ctx, config); err != nil {
		return ProviderConfig{}, err
	}
	runtime, err := runtimeForConfig(config, bundle.AppSecret, expectedRevision+1)
	if err != nil {
		return ProviderConfig{}, err
	}
	stored, err := s.repository.SaveProviderConfig(ctx, providerConfigRecord{Config: config}, secretUpdate, expectedRevision)
	if err != nil {
		return ProviderConfig{}, err
	}
	runtime.revision = stored.Config.Revision
	s.storeRuntime(stored.Config.OrganizationID, stored.Config.ID, runtime)
	public := publicProviderConfig(stored)
	applySecretBundleMetadata(&public, bundle)
	s.notifyConfigSaved(public)
	return public, nil
}

func (s *service) checkProviderIMClaims(ctx context.Context, config ProviderConfig, bundle providerSecretBundle) error {
	checker, ok := s.repository.(imApplicationClaimChecker)
	if !ok || (!config.MessageEnabled && !config.LoginEnabled && !config.ContentEnabled && !config.LarkCLIEnabled) {
		return nil
	}
	if strings.TrimSpace(config.AppID) != "" {
		if err := checker.CheckIMApplicationClaim(ctx, config.OrganizationID, config.ID, config.AppID); err != nil {
			return err
		}
	}
	botID := firstNonEmptyString(strings.TrimSpace(bundle.BotID), strings.TrimSpace(config.BotID))
	if botID != "" && botID != strings.TrimSpace(config.AppID) {
		return checker.CheckIMApplicationClaim(ctx, config.OrganizationID, config.ID, botID)
	}
	return nil
}

// discoverTenant replaces a client-supplied tenant with the one the provider
// reports for the application credentials. Verification runs when a secret
// was just supplied, when the App ID differs from the stored configuration,
// or when no tenant has been recorded yet; otherwise the stored tenant is
// kept so toggling a policy does not require a provider round trip. Without
// a usable secret nothing can be verified and the tenant stays empty.
func (s *service) discoverTenant(ctx context.Context, config ProviderConfig, plaintext string, secretSupplied bool) (ProviderConfig, error) {
	if !tenantVerifiable(config.ID) {
		return config, nil
	}
	storedTenant, err := s.storedTenantForConfig(ctx, config)
	if err != nil {
		return ProviderConfig{}, err
	}
	config.ExternalTenantID = storedTenant
	if plaintext == "" || !secretSupplied && config.ExternalTenantID != "" {
		return config, nil
	}
	tenant, err := s.verifyTenant(ctx, config.Region, config.AppID, plaintext)
	if err != nil {
		return ProviderConfig{}, err
	}
	config.ExternalTenantID = tenant.TenantKey
	return config, nil
}

func (s *service) storedTenantForConfig(ctx context.Context, config ProviderConfig) (string, error) {
	stored, err := s.repository.GetProviderConfig(ctx, config.OrganizationID, config.ID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return "", nil
		}
		return "", err
	}
	if stored.Config.AppID == config.AppID && stored.Config.Region == config.Region {
		return stored.Config.ExternalTenantID, nil
	}
	return "", nil
}

func (s *service) ActivateProvider(ctx context.Context, principal Principal, request ActivateProviderRequest) (OrganizationIMPolicy, error) {
	request.OrganizationID = normalizeOrganizationID(request.OrganizationID)
	request.Provider = normalizeProvider(request.Provider)
	if !CapabilitiesForProvider(request.Provider).OrganizationIM {
		return OrganizationIMPolicy{}, ErrInvalid
	}
	if !s.canManageProvider(ctx, principal, request.OrganizationID) {
		return OrganizationIMPolicy{}, ErrForbidden
	}
	if err := s.validateActivatableProvider(ctx, request.OrganizationID, request.Provider); err != nil {
		return OrganizationIMPolicy{}, err
	}
	return s.saveActiveProviderPolicy(ctx, principal.SubjectID, request)
}

func (s *service) validateActivatableProvider(ctx context.Context, organizationID, provider string) error {
	record, err := s.repository.GetProviderConfig(ctx, organizationID, provider)
	if err != nil {
		return err
	}
	if !allowsCredentialFreeIMActivation(record.Config.ID) && (!record.Config.SecretConfigured || !record.Config.LoginEnabled && !record.Config.ContentEnabled) {
		return ErrProviderUnavailable
	}
	return nil
}

func (s *service) saveActiveProviderPolicy(ctx context.Context, actorID string, request ActivateProviderRequest) (OrganizationIMPolicy, error) {
	current, err := s.repository.GetOrganizationIMPolicy(ctx, request.OrganizationID)
	if errors.Is(err, ErrNotFound) {
		current = OrganizationIMPolicy{OrganizationID: request.OrganizationID}
	} else if err != nil {
		return OrganizationIMPolicy{}, err
	}
	if current.Revision != request.ExpectedRevision {
		return OrganizationIMPolicy{}, ErrRevisionConflict
	}
	if current.ActiveProvider != "" && current.ActiveProvider != request.Provider {
		if s.bindingGuard == nil || s.bindingGuard.CanSwitchProvider(ctx, request.OrganizationID, current.ActiveProvider, request.Provider) != nil {
			return OrganizationIMPolicy{}, ErrIdentityRebindRequired
		}
	}
	current.ActiveProvider = request.Provider
	current.UpdatedBy = actorID
	current.UpdatedAt = s.now()
	return s.repository.SaveOrganizationIMPolicy(ctx, current, request.ExpectedRevision)
}

func normalizeProvider(value string) string { return strings.ToLower(strings.TrimSpace(value)) }
func normalizeOrganizationID(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return defaultOrganizationID
	}
	return value
}
