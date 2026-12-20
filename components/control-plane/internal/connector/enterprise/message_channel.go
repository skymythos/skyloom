package enterpriseconnector

import (
	"context"
	"errors"
	"strings"
)

// MessageChannelConfig is the in-process view the composition root needs to
// hold a bot long connection. AppSecret never serializes; the type is not an
// HTTP payload.
type MessageChannelConfig struct {
	ProviderConfig
	AppSecret string `json:"-"`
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
// MessageEnabled flag is set together with its decrypted secret. An
// organization without a message-enabled provider yields a zero config and no
// error; the caller reads MessageEnabled to tell the two apart.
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
	if !tenantVerifiable(selected.Config.ID) || strings.TrimSpace(selected.Config.ExternalTenantID) == "" {
		return MessageChannelConfig{}, ErrInvalid
	}
	secret, err := s.unwrap(ctx, selected.Secret, providerSecretAAD(organizationID, selected.Config.ID, selected.SecretRevision))
	if err != nil || len(secret) == 0 {
		return MessageChannelConfig{}, ErrSecretUnavailable
	}
	return MessageChannelConfig{ProviderConfig: publicProviderConfig(*selected), AppSecret: string(secret)}, nil
}

// ensureSingleMessageChannel rejects a save that would leave two providers
// of one organization message-enabled. The composition root runs exactly one
// long connection per organization; the Postgres partial unique index is the
// last line of defense for concurrent saves.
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
