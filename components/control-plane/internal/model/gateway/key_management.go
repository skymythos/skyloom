package llmgateway

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway/keymanagement"
)

var (
	ErrKeyManagementUnavailable   = errors.New("gateway key management is unavailable")
	ErrKeyManagementAuthorization = errors.New("gateway management credential was rejected")
	ErrKeyManagementBinding       = errors.New("gateway management target has existing deliveries")
)

type KeyManagementRequest struct {
	GatewayID        string `json:"gatewayId"`
	Enabled          bool   `json:"enabled"`
	Provider         string `json:"provider,omitempty"`
	BaseURL          string `json:"baseUrl,omitempty"`
	Scope            string `json:"scope,omitempty"`
	UserID           string `json:"userId,omitempty"`
	MemberID         string `json:"memberId,omitempty"`
	Quota            int64  `json:"quota,omitempty"`
	Token            string `json:"token,omitempty"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

type KeyManagementStatus struct {
	GatewayID  string `json:"gatewayId"`
	Enabled    bool   `json:"enabled"`
	Provider   string `json:"provider,omitempty"`
	BaseURL    string `json:"baseUrl,omitempty"`
	Scope      string `json:"scope,omitempty"`
	UserID     string `json:"userId,omitempty"`
	MemberID   string `json:"memberId,omitempty"`
	Quota      int64  `json:"quota,omitempty"`
	Configured bool   `json:"configured"`
	Revision   uint64 `json:"revision"`
	Ready      int    `json:"ready"`
	Pending    int    `json:"pending"`
	Failed     int    `json:"failed"`
}

type keyConfig struct {
	KeyManagementStatus
	inferenceURL, ciphertext, keyVersion string
}

func validCatalogType(value string) bool {
	switch value {
	case "", "auto", "apigo", "openrouter", "llmgateway", "new-api", "one-api", "custom":
		return true
	default:
		return false
	}
}

func (r *Registry) keyStore(ctx context.Context, gatewayID string) (*PostgresRepository, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	if !idPattern.MatchString(gatewayID) || gatewayID == "managed-maas" {
		return nil, ErrInvalid
	}
	store, ok := r.repository.(*PostgresRepository)
	if !ok || store.pool == nil {
		return nil, ErrKeyManagementUnavailable
	}
	return store, nil
}

func (r *Registry) KeyManagementStatus(ctx context.Context, gatewayID string) (KeyManagementStatus, error) {
	store, err := r.keyStore(ctx, gatewayID)
	if err != nil {
		return KeyManagementStatus{}, err
	}
	if _, err = r.getGatewayKind(ctx, gatewayID, GatewayKindLLM); err != nil {
		return KeyManagementStatus{}, err
	}
	c, err := store.currentKeyConfig(ctx, gatewayID)
	if err != nil {
		return KeyManagementStatus{}, err
	}
	c.Ready, c.Pending, c.Failed, err = store.keyDeliveryCounts(ctx, gatewayID)
	return c.status(), err
}

func (r *Registry) VerifyKeyManagement(ctx context.Context, input KeyManagementRequest) (KeyManagementStatus, error) {
	store, err := r.keyStore(ctx, input.GatewayID)
	if err != nil {
		return KeyManagementStatus{}, err
	}
	c, err := r.prepareKeyConfig(ctx, store, input)
	if err != nil {
		return KeyManagementStatus{}, err
	}
	return c.status(), nil
}

func (r *Registry) SaveKeyManagement(ctx context.Context, input KeyManagementRequest) (KeyManagementStatus, error) {
	store, err := r.keyStore(ctx, input.GatewayID)
	if err != nil {
		return KeyManagementStatus{}, err
	}
	var saved keyConfig
	err = store.withKeyManagementLock(ctx, input.GatewayID, func() error {
		saved, err = r.commitKeyManagement(ctx, store, input)
		return err
	})
	if errors.Is(err, errKeyManagementBusy) {
		return KeyManagementStatus{}, ErrRevisionConflict
	}
	if err != nil {
		return KeyManagementStatus{}, err
	}
	return saved.status(), nil
}

func (r *Registry) commitKeyManagement(ctx context.Context, store *PostgresRepository, input KeyManagementRequest) (keyConfig, error) {
	gateway, err := r.getGatewayKind(ctx, input.GatewayID, GatewayKindLLM)
	if err != nil {
		return keyConfig{}, err
	}
	config, err := r.prepareKeyConfig(ctx, store, input)
	if err != nil {
		return keyConfig{}, err
	}
	if config.Enabled {
		if config.inferenceURL != "" && config.inferenceURL != gateway.BaseURL {
			return keyConfig{}, ErrKeyManagementBinding
		}
		if err = r.CheckManagedGateway(ctx, gateway.ID, gateway.BaseURL); err != nil {
			return keyConfig{}, err
		}
		config.inferenceURL = gateway.BaseURL
	}
	if config.Revision == 0 && !config.Enabled {
		return config, nil
	}
	return store.saveKeyConfig(ctx, config)
}

func (r *Registry) prepareKeyConfig(ctx context.Context, store *PostgresRepository, input KeyManagementRequest) (keyConfig, error) {
	current, err := store.currentKeyConfig(ctx, input.GatewayID)
	if err != nil {
		return keyConfig{}, err
	}
	if current.Revision != input.ExpectedRevision {
		return keyConfig{}, ErrRevisionConflict
	}
	if !input.Enabled {
		current.Enabled = false
		return current, nil
	}
	next, err := r.proposedKeyConfig(ctx, current, input)
	if err != nil {
		return keyConfig{}, err
	}
	if current.Revision != 0 && next.binding() != current.binding() {
		var inUse bool
		err = store.query.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM llm_gateway_key_deliveries WHERE gateway_id=$1 AND (attempted OR key_id<>''))", input.GatewayID).Scan(&inUse)
		if err != nil {
			return keyConfig{}, err
		}
		if inUse {
			return keyConfig{}, ErrKeyManagementBinding
		}
	}
	if err = r.verifyKeyBackend(ctx, next); err != nil {
		return keyConfig{}, err
	}
	return next, nil
}

func (r *Registry) proposedKeyConfig(ctx context.Context, current keyConfig, input KeyManagementRequest) (keyConfig, error) {
	next := keyConfig{KeyManagementStatus: KeyManagementStatus{GatewayID: current.GatewayID, Revision: current.Revision, Enabled: true,
		Provider: input.Provider, BaseURL: strings.TrimRight(strings.TrimSpace(input.BaseURL), "/"), Scope: input.Scope, UserID: input.UserID, MemberID: input.MemberID, Quota: input.Quota},
		inferenceURL: current.inferenceURL}
	if err := next.validate(); err != nil {
		return keyConfig{}, err
	}
	if input.Token == "" {
		if current.ciphertext == "" || current.binding() != next.binding() {
			return keyConfig{}, ErrSecretUnavailable
		}
		next.ciphertext, next.keyVersion = current.ciphertext, current.keyVersion
		return next, nil
	}
	if !validManagedSecret(input.Token) {
		return keyConfig{}, ErrInvalid
	}
	next.keyVersion = r.keys.Version()
	var err error
	next.ciphertext, err = r.keys.Wrap(ctx, []byte(input.Token), []byte(next.binding()))
	return next, err
}

func (c keyConfig) validate() error {
	if c.MemberID != "" && c.Provider != "apigo" {
		return ErrInvalid
	}
	if c.Quota < 0 || c.Quota > 1<<53-1 {
		return ErrInvalid
	}
	switch c.Provider {
	case "apigo", "custom", "openrouter", "llmgateway", "new-api", "one-api":
	default:
		return ErrInvalid
	}
	for _, field := range []string{c.BaseURL, c.Scope, c.UserID, c.MemberID} {
		if len(field) > 2048 || strings.TrimSpace(field) != field || strings.ContainsAny(field, "\x00\r\n") {
			return ErrInvalid
		}
	}
	return nil
}

func (r *Registry) verifyKeyBackend(ctx context.Context, c keyConfig) error {
	backend, err := r.keyBackend(ctx, c, "verify", "")
	if err == nil {
		err = backend.Check(ctx)
	}
	switch {
	case err == nil:
		return nil
	case errors.Is(err, keymanagement.ErrInvalid):
		return ErrInvalid
	case errors.Is(err, keymanagement.ErrUnauthenticated):
		return ErrKeyManagementAuthorization
	default:
		return ErrKeyManagementUnavailable
	}
}

func (r *Registry) keyBackend(ctx context.Context, c keyConfig, installation, userID string) (keymanagement.Backend, error) {
	secret, err := r.keys.Unwrap(ctx, c.keyVersion, c.ciphertext, []byte(c.binding()))
	if err != nil {
		return nil, ErrSecretUnavailable
	}
	config := keymanagement.Config{Provider: c.Provider, BaseURL: c.BaseURL, Token: string(secret), Scope: c.Scope, UserID: c.UserID, MemberID: c.MemberID, Quota: c.Quota}
	switch c.Provider {
	case "apigo":
		return keymanagement.NewApiGo(config)
	case "custom":
		return keymanagement.NewCustom(config, installation, c.GatewayID, userID)
	default:
		return keymanagement.New(config)
	}
}

func (c keyConfig) binding() string {
	binding := fmt.Sprintf("llm-key-management\x00%s\x00%s\x00%s\x00%s\x00%s", c.GatewayID, c.Provider, c.BaseURL, c.Scope, c.UserID)
	if c.MemberID != "" {
		binding += "\x00" + c.MemberID
	}
	return binding
}

func (c keyConfig) status() KeyManagementStatus {
	value := c.KeyManagementStatus
	value.Configured = c.ciphertext != ""
	return value
}

func (r *PostgresRepository) currentKeyConfig(ctx context.Context, id string) (keyConfig, error) {
	c, err := r.keyConfig(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return keyConfig{KeyManagementStatus: KeyManagementStatus{GatewayID: id}}, nil
	}
	return c, err
}
