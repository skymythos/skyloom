package enterpriseconnector

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
)

// MessageChannelConfig is the in-process view the composition root needs to
// hold a bot long connection. Secrets never serialize; the type is not an
// HTTP payload.
type MessageChannelConfig struct {
	ProviderConfig
	AppSecret     string `json:"-"`
	BotToken      string `json:"-"`
	AppToken      string `json:"-"`
	SigningSecret string `json:"-"`
	BotSecret     string `json:"-"`
	RobotCode     string `json:"-"`
}

type providerSecretBundle struct {
	Version       int    `json:"v"`
	AppSecret     string `json:"appSecret,omitempty"`
	BotID         string `json:"botId,omitempty"`
	BotSecret     string `json:"botSecret,omitempty"`
	BotToken      string `json:"botToken,omitempty"`
	AppToken      string `json:"appToken,omitempty"`
	SigningSecret string `json:"signingSecret,omitempty"`
}

func decodeProviderSecretBundle(raw []byte) providerSecretBundle {
	text := string(raw)
	if strings.HasPrefix(text, `{"v":1`) {
		var b providerSecretBundle
		if json.Unmarshal(raw, &b) == nil && b.Version == 1 {
			return b
		}
	}
	return providerSecretBundle{Version: 1, AppSecret: text}
}

func encodeProviderSecretBundle(b providerSecretBundle) []byte {
	if !b.hasExtendedFields() {
		return []byte(b.AppSecret)
	}
	b.Version = 1
	raw, err := json.Marshal(b)
	if err != nil {
		return []byte(b.AppSecret)
	}
	return raw
}

func (b providerSecretBundle) hasExtendedFields() bool {
	return b.BotID != "" || b.BotSecret != "" || b.BotToken != "" || b.AppToken != "" || b.SigningSecret != ""
}

func (b providerSecretBundle) isEmpty() bool {
	return b.AppSecret == "" && !b.hasExtendedFields()
}

func applySecretBundleMetadata(cfg *ProviderConfig, b providerSecretBundle) {
	if cfg == nil {
		return
	}
	if cfg.BotID == "" && b.BotID != "" {
		cfg.BotID = b.BotID
	}
	cfg.SecretConfigured = b.AppSecret != "" || b.hasExtendedFields()
	cfg.BotTokenConfigured = b.BotToken != ""
	cfg.AppTokenConfigured = b.AppToken != ""
	cfg.SigningSecretConfigured = b.SigningSecret != ""
	cfg.BotSecretConfigured = b.BotSecret != ""
}

func applySecretUpdate(current *string, update *string) error {
	if update == nil {
		return nil
	}
	value := strings.TrimSpace(*update)
	if value == "" || value != *update || len(value) > 16<<10 {
		return ErrInvalid
	}
	*current = value
	return nil
}

func mergeProviderSecretBundle(prev providerSecretBundle, request SaveProviderConfigRequest) (providerSecretBundle, bool, error) {
	next := prev
	next.Version = 1
	changed := hasSecretPointerUpdate(request)
	if botID := strings.TrimSpace(request.Config.BotID); botID != prev.BotID {
		if len(botID) > 256 {
			return providerSecretBundle{}, false, ErrInvalid
		}
		next.BotID = botID
		changed = true
	}
	updates := []struct {
		dst *string
		src *string
	}{
		{&next.AppSecret, request.AppSecret},
		{&next.BotToken, request.BotToken},
		{&next.AppToken, request.AppToken},
		{&next.SigningSecret, request.SigningSecret},
		{&next.BotSecret, request.BotSecret},
	}
	for _, u := range updates {
		if err := applySecretUpdate(u.dst, u.src); err != nil {
			return providerSecretBundle{}, false, err
		}
	}
	return next, changed, nil
}

func hasSecretPointerUpdate(r SaveProviderConfigRequest) bool {
	return r.AppSecret != nil || r.BotToken != nil || r.AppToken != nil || r.SigningSecret != nil || r.BotSecret != nil
}

func validateMessageChannelBundle(cfg ProviderConfig, b providerSecretBundle) error {
	if !cfg.MessageEnabled {
		return nil
	}
	if strings.TrimSpace(cfg.ExternalTenantID) == "" {
		return ErrInvalid
	}
	switch cfg.ID {
	case "lark", "feishu", "dingtalk":
		return requireAppIDAndSecret(cfg, b)
	case "slack":
		return validateSlackBotBundle(cfg, b)
	case "wecom":
		return validateWeComBotBundle(cfg, b)
	default:
		return ErrInvalid
	}
}

func requireAppIDAndSecret(cfg ProviderConfig, b providerSecretBundle) error {
	if strings.TrimSpace(cfg.AppID) == "" || b.AppSecret == "" {
		return ErrInvalid
	}
	return nil
}

func validateSlackBotBundle(cfg ProviderConfig, b providerSecretBundle) error {
	botID := firstNonEmptyString(strings.TrimSpace(b.BotID), strings.TrimSpace(cfg.BotID), strings.TrimSpace(cfg.AppID))
	validAppTok := b.AppToken == "" || strings.HasPrefix(b.AppToken, "xapp-")
	hasTransport := b.SigningSecret != "" || strings.HasPrefix(b.AppToken, "xapp-")
	if botID == "" || !strings.HasPrefix(b.BotToken, "xoxb-") || !validAppTok || !hasTransport {
		return ErrInvalid
	}
	return nil
}

func validateWeComBotBundle(cfg ProviderConfig, b providerSecretBundle) error {
	if firstNonEmptyString(strings.TrimSpace(b.BotID), strings.TrimSpace(cfg.BotID)) == "" || b.BotSecret == "" {
		return ErrInvalid
	}
	return nil
}

func (s *service) decorateProviderConfig(ctx context.Context, record providerConfigRecord) ProviderConfig {
	value := publicProviderConfig(record)
	if record.Secret.Ciphertext == "" || record.Secret.KeyVersion == "" {
		return value
	}
	raw, err := s.unwrap(ctx, record.Secret, providerSecretAAD(record.Config.OrganizationID, record.Config.ID, record.SecretRevision))
	if err != nil {
		return value
	}
	applySecretBundleMetadata(&value, decodeProviderSecretBundle(raw))
	return value
}

// ProviderConfigObserver is told after every persisted provider configuration
// change so a controller can reconcile without polling on a short interval.
// Implementations must return quickly and must not call back into Service.
type ProviderConfigObserver interface {
	ProviderConfigSaved(ProviderConfig)
}

// ProviderConfigObserverFunc adapts a function to ProviderConfigObserver.
type ProviderConfigObserverFunc func(ProviderConfig)

func (f ProviderConfigObserverFunc) ProviderConfigSaved(value ProviderConfig) { f(value) }

// ResolveMessageChannel returns the one provider of the organization whose
// MessageEnabled flag is set together with its decrypted secret bundle.
func (s *service) ResolveMessageChannel(ctx context.Context, organizationID string) (MessageChannelConfig, error) {
	organizationID = normalizeOrganizationID(organizationID)
	records, err := s.repository.ListProviderConfigs(ctx, organizationID)
	if err != nil {
		return MessageChannelConfig{}, err
	}
	var selected *providerConfigRecord
	for index := range records {
		if !records[index].Config.MessageEnabled {
			continue
		}
		if selected != nil {
			return MessageChannelConfig{}, ErrInvalid
		}
		selected = &records[index]
	}
	if selected == nil {
		return MessageChannelConfig{}, nil
	}
	if s.bindingGuard != nil && s.bindingGuard.CanUseOrganization(ctx, organizationID) != nil {
		return MessageChannelConfig{}, ErrForbidden
	}
	if strings.TrimSpace(selected.Config.ExternalTenantID) == "" {
		return MessageChannelConfig{}, ErrInvalid
	}
	raw, err := s.unwrap(ctx, selected.Secret, providerSecretAAD(organizationID, selected.Config.ID, selected.SecretRevision))
	if err != nil || len(raw) == 0 {
		return MessageChannelConfig{}, ErrSecretUnavailable
	}
	bundle := decodeProviderSecretBundle(raw)
	if err := validateMessageChannelBundle(selected.Config, bundle); err != nil {
		return MessageChannelConfig{}, err
	}
	pub := publicProviderConfig(*selected)
	applySecretBundleMetadata(&pub, bundle)
	robotCode := ""
	if pub.ID == "dingtalk" {
		robotCode = firstNonEmptyString(pub.BotID, pub.AppID)
	}
	return MessageChannelConfig{
		ProviderConfig: pub,
		AppSecret:      bundle.AppSecret,
		BotToken:       bundle.BotToken,
		AppToken:       bundle.AppToken,
		SigningSecret:  bundle.SigningSecret,
		BotSecret:      bundle.BotSecret,
		RobotCode:      robotCode,
	}, nil
}

// ensureSingleMessageChannel rejects a save that would leave two providers
// of one organization message-enabled.
func (s *service) ensureSingleMessageChannel(ctx context.Context, config ProviderConfig) error {
	if !config.MessageEnabled {
		return nil
	}
	records, err := s.repository.ListProviderConfigs(ctx, config.OrganizationID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	for _, record := range records {
		if record.Config.ID != config.ID && record.Config.MessageEnabled {
			return ErrRevisionConflict
		}
	}
	return nil
}

func (s *service) notifyConfigSaved(config ProviderConfig) {
	if s.observer != nil {
		s.observer.ProviderConfigSaved(config)
	}
}
