package enterpriseconnector

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// verificationTimeout bounds one credential check. The official verifier
// carries the same limit on its HTTP client; the context guards fakes too.
const verificationTimeout = 10 * time.Second

// VerifyProviderCredentialsRequest asks the provider which tenant owns the
// application. AppSecret nil reuses the stored secret so an administrator can
// re-verify without typing it again.
type VerifyProviderCredentialsRequest struct {
	OrganizationID   string         `json:"organizationId"`
	Provider         string         `json:"provider"`
	Region           ProviderRegion `json:"region"`
	AppID            string         `json:"appId"`
	AppSecret        *string        `json:"appSecret,omitempty"`
	ExpectedRevision uint64         `json:"expectedRevision"`
}

type VerifiedTenant struct {
	TenantKey  string `json:"tenantKey"`
	TenantName string `json:"tenantName"`
}

// TenantVerifier proves that an application credential pair is valid and
// reports the tenant that owns it. It must not persist anything and must not
// leak the secret or raw provider responses through its error.
type TenantVerifier interface {
	VerifyTenant(ctx context.Context, region ProviderRegion, appID, appSecret string) (VerifiedTenant, error)
}

func (s *service) VerifyProviderCredentials(ctx context.Context, principal Principal, request VerifyProviderCredentialsRequest) (VerifiedTenant, error) {
	request.OrganizationID = normalizeOrganizationID(request.OrganizationID)
	request.Provider = normalizeProvider(request.Provider)
	request.AppID = strings.TrimSpace(request.AppID)
	if !s.canManageProvider(ctx, principal, request.OrganizationID) {
		return VerifiedTenant{}, ErrForbidden
	}
	if !tenantVerifiable(request.Provider) || request.AppID == "" || len(request.AppID) > 256 || !validProviderRegion(request.Provider, request.Region) {
		return VerifiedTenant{}, ErrInvalid
	}
	secret, err := s.verificationSecret(ctx, request)
	if err != nil {
		return VerifiedTenant{}, err
	}
	return s.verifyTenant(ctx, request.Region, request.AppID, secret)
}

// verifyTenant is shared by the explicit command, SaveProviderConfig and the
// environment bootstrap so every path classifies provider failures the same.
func (s *service) verifyTenant(ctx context.Context, region ProviderRegion, appID, secret string) (VerifiedTenant, error) {
	ctx, cancel := context.WithTimeout(ctx, verificationTimeout)
	defer cancel()
	tenant, err := s.tenantVerifier.VerifyTenant(ctx, region, appID, secret)
	if err != nil {
		switch {
		case errors.Is(err, ErrCredentialsRejected):
			return VerifiedTenant{}, ErrCredentialsRejected
		case errors.Is(err, ErrScopeMissing):
			return VerifiedTenant{}, ErrScopeMissing
		}
		return VerifiedTenant{}, ErrProviderUnavailable
	}
	tenant.TenantKey, tenant.TenantName = strings.TrimSpace(tenant.TenantKey), strings.TrimSpace(tenant.TenantName)
	if tenant.TenantKey == "" || len(tenant.TenantKey) > 512 || len(tenant.TenantName) > 512 {
		return VerifiedTenant{}, ErrProviderUnavailable
	}
	return tenant, nil
}

func (s *service) verificationSecret(ctx context.Context, request VerifyProviderCredentialsRequest) (string, error) {
	record, err := s.repository.GetProviderConfig(ctx, request.OrganizationID, request.Provider)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return "", err
	}
	if record.Config.Revision != request.ExpectedRevision {
		return "", ErrRevisionConflict
	}
	if request.AppSecret != nil {
		secret := strings.TrimSpace(*request.AppSecret)
		if secret == "" || secret != *request.AppSecret || len(secret) > 16<<10 {
			return "", ErrInvalid
		}
		return secret, nil
	}
	// Re-verification with the stored secret only makes sense for the stored
	// application; a different App ID would silently probe the old secret.
	if record.Config.AppID != request.AppID || record.Config.Region != request.Region || record.Secret.Ciphertext == "" {
		return "", ErrSecretUnavailable
	}
	plaintext, err := s.unwrap(ctx, record.Secret, providerSecretAAD(request.OrganizationID, request.Provider, record.SecretRevision))
	if err != nil || len(plaintext) == 0 {
		return "", ErrSecretUnavailable
	}
	return string(plaintext), nil
}

func (s *service) canManageProvider(ctx context.Context, principal Principal, organizationID string) bool {
	if !principal.CanAdminOrganization(organizationID) || strings.TrimSpace(principal.SubjectID) == "" {
		return false
	}
	return s.bindingGuard == nil || s.bindingGuard.CanUseOrganization(ctx, organizationID) == nil
}

// tenantVerifiable reports providers whose tenant is discovered from the
// application credentials. Slack keeps the administrator-entered Workspace ID.
func tenantVerifiable(provider string) bool { return provider == "lark" || provider == "feishu" }

func validProviderRegion(provider string, region ProviderRegion) bool {
	switch provider {
	case "lark":
		return region == ProviderRegionFeishu || region == ProviderRegionLark
	case "feishu":
		return region == ProviderRegionFeishu
	case "slack":
		return region == ProviderRegionGlobal
	case "wecom", "dingtalk":
		return region == ProviderRegionChina
	default:
		return false
	}
}

func (s *service) BootstrapProviderConfig(ctx context.Context, request BootstrapProviderConfigRequest) (ProviderConfig, bool, error) {
	if existing, handled, err := s.loadExistingBootstrapProvider(ctx, &request); handled || err != nil {
		return existing, false, err
	}
	config, secret, err := s.prepareBootstrapConfig(ctx, request)
	if err != nil {
		return ProviderConfig{}, false, err
	}
	return s.commitBootstrapProvider(ctx, config, secret)
}

func (s *service) loadExistingBootstrapProvider(ctx context.Context, request *BootstrapProviderConfigRequest) (ProviderConfig, bool, error) {
	if !CapabilitiesForProvider(normalizeProvider(request.Config.ID)).OrganizationIM {
		return ProviderConfig{}, false, ErrInvalid
	}
	request.Config.OrganizationID = normalizeOrganizationID(request.Config.OrganizationID)
	id := normalizeProvider(request.Config.ID)
	current, err := s.repository.GetProviderConfig(ctx, request.Config.OrganizationID, id)
	if err == nil {
		if loadErr := s.loadProviderRecord(ctx, current); loadErr != nil {
			return ProviderConfig{}, true, loadErr
		}
		return publicProviderConfig(current), true, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return ProviderConfig{}, true, err
	}
	return ProviderConfig{}, false, nil
}

func (s *service) prepareBootstrapConfig(ctx context.Context, request BootstrapProviderConfigRequest) (ProviderConfig, string, error) {
	config, err := canonicalProviderConfig(request.Config)
	if err != nil {
		return ProviderConfig{}, "", err
	}
	secret := strings.TrimSpace(request.AppSecret)
	if secret == "" || secret != request.AppSecret || len(secret) > 16<<10 {
		return ProviderConfig{}, "", ErrInvalid
	}
	config.UpdatedBy = strings.TrimSpace(request.UpdatedBy)
	if config.UpdatedBy == "" {
		config.UpdatedBy = "environment"
	}
	config.UpdatedAt = s.now()
	if err := s.confirmBootstrapTenant(ctx, &config, secret); err != nil {
		return ProviderConfig{}, "", err
	}
	if err = validateProviderCapabilities(config); err != nil {
		return ProviderConfig{}, "", err
	}
	return config, secret, nil
}

func (s *service) confirmBootstrapTenant(ctx context.Context, config *ProviderConfig, secret string) error {
	if !tenantVerifiable(config.ID) {
		return nil
	}
	// The environment may omit the tenant; it is discovered with the
	// same credentials an administrator would verify in the Console. A
	// provided value is still confirmed so a stale secret cannot bind a
	// wrong tenant at boot.
	tenant, verifyErr := s.verifyTenant(ctx, config.Region, config.AppID, secret)
	if verifyErr != nil {
		return fmt.Errorf("discover %s tenant for app %q: %w", config.ID, config.AppID, verifyErr)
	}
	if config.ExternalTenantID != "" && config.ExternalTenantID != tenant.TenantKey {
		return fmt.Errorf("discover %s tenant for app %q: configured tenant %q does not match discovered tenant %q: %w", config.ID, config.AppID, config.ExternalTenantID, tenant.TenantKey, ErrCredentialsRejected)
	}
	config.ExternalTenantID = tenant.TenantKey
	return nil
}

func (s *service) commitBootstrapProvider(ctx context.Context, config ProviderConfig, secret string) (ProviderConfig, bool, error) {
	wrapped, err := s.wrap(ctx, []byte(secret), providerSecretAAD(config.OrganizationID, config.ID, 1))
	if err != nil {
		return ProviderConfig{}, false, err
	}
	runtime, err := runtimeForConfig(config, secret, 1)
	if err != nil {
		return ProviderConfig{}, false, err
	}
	stored, err := s.repository.SaveProviderConfig(ctx, providerConfigRecord{Config: config}, &wrapped, 0)
	if errors.Is(err, ErrRevisionConflict) {
		return s.loadConflictingBootstrapProvider(ctx, config.OrganizationID, config.ID)
	}
	if err != nil {
		return ProviderConfig{}, false, err
	}
	runtime.revision = stored.Config.Revision
	s.storeRuntime(stored.Config.OrganizationID, stored.Config.ID, runtime)
	if _, policyErr := s.repository.GetOrganizationIMPolicy(ctx, stored.Config.OrganizationID); errors.Is(policyErr, ErrNotFound) {
		_, _ = s.repository.SaveOrganizationIMPolicy(ctx, OrganizationIMPolicy{OrganizationID: stored.Config.OrganizationID, ActiveProvider: stored.Config.ID, UpdatedBy: config.UpdatedBy, UpdatedAt: s.now()}, 0)
	}
	public := publicProviderConfig(stored)
	s.notifyConfigSaved(public)
	return public, true, nil
}

func (s *service) loadConflictingBootstrapProvider(ctx context.Context, organizationID, id string) (ProviderConfig, bool, error) {
	current, err := s.repository.GetProviderConfig(ctx, organizationID, id)
	if err != nil {
		return ProviderConfig{}, false, err
	}
	if loadErr := s.loadProviderRecord(ctx, current); loadErr != nil {
		return ProviderConfig{}, false, loadErr
	}
	return publicProviderConfig(current), false, nil
}

func (s *service) reloadProviderConfigs(ctx context.Context) error {
	records, err := s.repository.ListProviderConfigs(ctx, "")
	if err != nil {
		return err
	}
	for _, record := range records {
		if err = s.loadProviderRecord(ctx, record); err != nil {
			return err
		}
	}
	return nil
}

func (s *service) loadProviderRecord(ctx context.Context, record providerConfigRecord) error {
	// 历史非 IM 登录配置保留在数据库中，但不再解密或装载为登录提供方。
	if !CapabilitiesForProvider(record.Config.ID).OrganizationIM {
		return nil
	}
	secret := ""
	if record.Config.SecretConfigured || record.Secret.Ciphertext != "" {
		plaintext, err := s.unwrap(ctx, record.Secret, providerSecretAAD(record.Config.OrganizationID, record.Config.ID, record.SecretRevision))
		if err != nil {
			return ErrSecretUnavailable
		}
		secret = decodeProviderSecretBundle(plaintext).AppSecret
	}
	runtime, err := runtimeForConfig(record.Config, secret, record.Config.Revision)
	if err != nil {
		return err
	}
	s.storeRuntime(record.Config.OrganizationID, record.Config.ID, runtime)
	return nil
}

func (s *service) resolveProviderSecretBundle(ctx context.Context, organizationID, id string, request SaveProviderConfigRequest) (providerSecretBundle, *tokenEnvelope, error) {
	var prev providerSecretBundle
	if request.ExpectedRevision != 0 {
		current, err := s.repository.GetProviderConfig(ctx, organizationID, id)
		if err != nil {
			return providerSecretBundle{}, nil, err
		}
		if current.Config.Revision != request.ExpectedRevision {
			return providerSecretBundle{}, nil, ErrRevisionConflict
		}
		if current.Secret.Ciphertext != "" {
			plaintext, err := s.unwrap(ctx, current.Secret, providerSecretAAD(organizationID, id, current.SecretRevision))
			if err != nil {
				return providerSecretBundle{}, nil, ErrSecretUnavailable
			}
			prev = decodeProviderSecretBundle(plaintext)
		}
	}
	next, changed, err := mergeProviderSecretBundle(prev, request)
	if err != nil {
		return providerSecretBundle{}, nil, err
	}
	if !changed || next.isEmpty() {
		return next, nil, nil
	}
	wrapped, err := s.wrap(ctx, encodeProviderSecretBundle(next), providerSecretAAD(organizationID, id, request.ExpectedRevision+1))
	if err != nil {
		return providerSecretBundle{}, nil, err
	}
	return next, &wrapped, nil
}

func (s *service) storeRuntime(organizationID, id string, runtime providerRuntime) {
	s.providerMu.Lock()
	defer s.providerMu.Unlock()
	s.providers[providerConfigKey(organizationID, id)] = runtime
}

func canonicalProviderConfig(value ProviderConfig) (ProviderConfig, error) {
	value.OrganizationID = normalizeOrganizationID(value.OrganizationID)
	value.ID = normalizeProvider(value.ID)
	value.Name = strings.TrimSpace(value.Name)
	value.AppID = strings.TrimSpace(value.AppID)
	value.ExternalTenantID = strings.TrimSpace(value.ExternalTenantID)
	value.PublicBaseURL = strings.TrimRight(strings.TrimSpace(value.PublicBaseURL), "/")

	if value.LarkCLIEnabled && !tenantVerifiable(value.ID) {
		return ProviderConfig{}, ErrInvalid
	}
	value.Capabilities = CapabilitiesForProvider(value.ID)
	if err := validateSupportedCapabilities(value); err != nil {
		return ProviderConfig{}, err
	}
	if !validProviderMetadata(value) || !validProviderPublicBaseURL(value.ID, value.PublicBaseURL) {
		return ProviderConfig{}, ErrInvalid
	}
	if configNeedsOAuthSecret(value) && strings.TrimSpace(value.PublicBaseURL) == "" {
		return ProviderConfig{}, ErrInvalid
	}
	value = providerCallbacks(value)
	value.SecretConfigured = false
	value.Revision = 0
	return value, nil
}

func validProviderMetadata(value ProviderConfig) bool {
	if !validProviderRegion(value.ID, value.Region) || value.Name == "" || len(value.Name) > 128 {
		return false
	}
	allowEmptyApp := (allowsCredentialFreeIMActivation(value.ID) && !configNeedsOAuthSecret(value) && !value.MessageEnabled) ||
		((value.ID == "slack" || value.ID == "wecom") && value.MessageEnabled && !configNeedsOAuthSecret(value))
	return (allowEmptyApp || value.AppID != "") && len(value.AppID) <= 256 && len(value.BotID) <= 256 && len(value.ExternalTenantID) <= 512 && len(value.PublicBaseURL) <= 2048
}

func validProviderPublicBaseURL(providerID, raw string) bool {
	if (allowsCredentialFreeIMActivation(providerID) || providerID == "slack") && raw == "" {
		return true
	}
	return validConsoleOrigin(raw)
}

func configNeedsOAuthSecret(value ProviderConfig) bool {
	return value.LoginEnabled || value.ContentEnabled || (tenantVerifiable(value.ID) && value.MessageEnabled) || (value.ID == "dingtalk" && value.MessageEnabled)
}

// configNeedsSecret reports whether any enabled capability needs the app
// secret at runtime.
func configNeedsSecret(value ProviderConfig) bool {
	return value.LoginEnabled || value.ContentEnabled || value.MessageEnabled
}

// validateProviderCapabilities runs after tenant discovery: an enabled
// capability needs a tenant boundary to check identities and messages
// against.
func validateProviderCapabilities(value ProviderConfig) error {
	if err := validateSupportedCapabilities(value); err != nil {
		return err
	}
	if CapabilitiesForProvider(value.ID).OrganizationIM && configNeedsSecret(value) && strings.TrimSpace(value.ExternalTenantID) == "" {
		return ErrInvalid
	}
	return nil
}

func runtimeForConfig(config ProviderConfig, secret string, revision uint64) (providerRuntime, error) {
	runtime := providerRuntime{revision: revision, loginEnabled: config.LoginEnabled, contentEnabled: config.ContentEnabled, messageEnabled: config.MessageEnabled, autoProvision: config.AutoProvision, connectionID: providerConnectionID(config.OrganizationID, config.ID), externalTenantID: config.ExternalTenantID, appID: config.AppID, managed: true, larkCLIEnabled: config.LarkCLIEnabled}
	if !config.LoginEnabled && !config.ContentEnabled {
		return runtime, nil
	}
	var provider Provider
	var err error
	switch config.ID {
	case "lark", "feishu":
		authorizationURL, apiBaseURL := "https://accounts.feishu.cn/open-apis/authen/v1/authorize", "https://open.feishu.cn"
		if config.Region == ProviderRegionLark {
			authorizationURL, apiBaseURL = "https://accounts.larksuite.com/open-apis/authen/v1/authorize", "https://open.larksuite.com"
		}
		// 仅开启自动开户时需要邮箱；关闭自动开户的登录和内容授权不扩大权限。
		// autoProvision=true → 请求邮箱读取，避免 user_info 成功但无邮箱导致开户失败。
		loginScopes := []string{"contact:user.base:readonly"}
		if config.AutoProvision {
			loginScopes = append(loginScopes, "contact:user.email:readonly")
		}
		provider, err = NewLarkAdapter(LarkConfig{ProviderID: config.ID, AppID: config.AppID, AppSecret: secret, AuthorizationURL: authorizationURL, APIBaseURL: apiBaseURL, RedirectURL: config.LoginCallbackURL, LoginScopes: loginScopes, ContentScopes: larkDocumentReadScopes(), UseApplicationScopes: config.LarkCLIEnabled, RequireContentSubject: config.LarkCLIEnabled, Issuer: apiBaseURL})
	case "slack":
		provider, err = NewSlackAdapter(SlackConfig{ClientID: config.AppID, ClientSecret: secret, WorkspaceID: config.ExternalTenantID, RedirectURL: config.LoginCallbackURL})
	case "dingtalk":
		provider, err = NewDingTalkAdapter(DingTalkConfig{ClientID: config.AppID, ClientSecret: secret, CorpID: config.ExternalTenantID, RedirectURL: config.LoginCallbackURL})
	case "wecom":
		provider, err = NewWeComAdapter(WeComConfig{CorpID: config.ExternalTenantID, AgentID: config.AppID, Secret: secret, RedirectURL: config.LoginCallbackURL})
	default:
		return providerRuntime{}, ErrProviderUnavailable
	}
	if err != nil {
		return providerRuntime{}, err
	}
	runtime.provider = provider
	return runtime, nil
}

func publicProviderConfig(record providerConfigRecord) ProviderConfig {
	value := record.Config
	value.SecretConfigured = record.Secret.Ciphertext != "" && record.Secret.KeyVersion != ""
	value.Capabilities = CapabilitiesForProvider(value.ID)
	return providerCallbacks(value)
}

func providerSecretAAD(organizationID, id string, revision uint64) []byte {
	return []byte(fmt.Sprintf("enterpriseconnector:provider:%s:%s:%d", normalizeOrganizationID(organizationID), normalizeProvider(id), revision))
}

// Identity links shipped before dynamic configuration use this stable
// connection ID. Provider configuration revisions must not fork that identity
// namespace or previously linked users would be unable to sign in.
func providerConnectionID(organizationID, id string) string {
	return normalizeOrganizationID(organizationID) + ":" + normalizeProvider(id)
}
