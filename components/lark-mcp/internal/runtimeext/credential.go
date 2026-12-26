package runtimeext

import (
	"context"
	"strings"

	"github.com/larksuite/cli/extension/credential"
)

const managedAppIDSentinel = "fusion-managed-app"

type ManagedCredentialProvider struct{}

func (p *ManagedCredentialProvider) Name() string {
	return "fusion-managed-user"
}

func (p *ManagedCredentialProvider) Priority() int {
	return 1
}

func (p *ManagedCredentialProvider) ResolveAccount(ctx context.Context) (*credential.Account, error) {
	if callCtx, ok := CallContextFromContext(ctx); ok {
		if callCtx.IsBotIdentity() {
			if strings.TrimSpace(callCtx.AppID) == "" || strings.TrimSpace(callCtx.TenantAccessToken) == "" {
				return nil, &credential.BlockError{Provider: p.Name(), Reason: "managed bot connection is required"}
			}
			return &credential.Account{
				AppID:               callCtx.AppID,
				AppSecret:           credential.NoAppSecret,
				Brand:               credential.Brand(callCtx.Provider),
				DefaultAs:           credential.IdentityBot,
				SupportedIdentities: credential.SupportsBot,
			}, nil
		}
		if strings.TrimSpace(callCtx.AppID) == "" || strings.TrimSpace(callCtx.UserAccessToken) == "" {
			return nil, &credential.BlockError{Provider: p.Name(), Reason: "managed user connection is required"}
		}
		return &credential.Account{
			AppID:               callCtx.AppID,
			AppSecret:           credential.NoAppSecret,
			Brand:               credential.Brand(callCtx.Provider),
			DefaultAs:           credential.IdentityUser,
			SupportedIdentities: credential.SupportsUser,
		}, nil
	}
	return &credential.Account{
		AppID:               managedAppIDSentinel,
		AppSecret:           credential.NoAppSecret,
		Brand:               credential.BrandFeishu,
		DefaultAs:           credential.IdentityUser,
		SupportedIdentities: credential.SupportsUser,
	}, nil
}

func (p *ManagedCredentialProvider) ResolveToken(ctx context.Context, spec credential.TokenSpec) (*credential.Token, error) {
	callCtx, ok := CallContextFromContext(ctx)
	if !ok || strings.TrimSpace(callCtx.AppID) == "" {
		return nil, &credential.BlockError{Provider: p.Name(), Reason: "managed connection is required"}
	}
	if callCtx.IsBotIdentity() {
		if strings.TrimSpace(callCtx.TenantAccessToken) == "" {
			return nil, &credential.BlockError{Provider: p.Name(), Reason: "managed bot connection is required"}
		}
		if spec.Type != credential.TokenTypeTAT {
			return nil, &credential.BlockError{Provider: p.Name(), Reason: "only bot identity is supported"}
		}
		return &credential.Token{
			Value:  managedTATSentinel,
			Scopes: strings.Join(callCtx.AppTenantScopes, " "),
			Source: p.Name(),
		}, nil
	}
	if strings.TrimSpace(callCtx.UserAccessToken) == "" {
		return nil, &credential.BlockError{Provider: p.Name(), Reason: "managed user connection is required"}
	}
	if spec.Type != credential.TokenTypeUAT {
		return nil, &credential.BlockError{Provider: p.Name(), Reason: "only user identity is supported"}
	}
	return &credential.Token{
		Value:  managedUATSentinel,
		Scopes: strings.Join(callCtx.GrantedScopes, " "),
		Source: p.Name(),
	}, nil
}
