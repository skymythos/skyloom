package llmgateway

import (
	"context"
	"errors"
	"math"
)

// StatusPersonalModelKeys 返回五个官方入口的本人凭据状态，即使从未保存过。
func (r *Registry) StatusPersonalModelKeys(ctx context.Context) ([]CredentialStatus, error) {
	userID, err := r.personalProviderUser(ctx)
	if err != nil {
		return nil, err
	}
	credentials, err := r.repository.ListCredentials(ctx, userID)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]encryptedCredential, len(credentials))
	for _, value := range credentials {
		byID[value.GatewayID] = value
	}
	result := make([]CredentialStatus, 0, len(personalProviders))
	for _, provider := range personalProviders {
		value, err := r.personalModelKeyStatus(ctx, provider, byID[provider.id])
		if err != nil {
			return nil, err
		}
		result = append(result, value)
	}
	return result, nil
}

func (r *Registry) personalModelKeyStatus(ctx context.Context, provider personalProvider, credential encryptedCredential) (CredentialStatus, error) {
	unconfigured := CredentialStatus{GatewayID: provider.id}
	if credential.Revision == 0 {
		return unconfigured, nil
	}
	gateway, err := provider.storedGateway(ctx, r.repository)
	if errors.Is(err, ErrNotFound) {
		return unconfigured, nil
	}
	if err != nil {
		return CredentialStatus{}, err
	}
	value := status(credential)
	value.NeedsReauthorization = value.Configured && !bindingMatches(gateway, credential.Ciphertext)
	value.Configured = value.Configured && !value.NeedsReauthorization
	return value, nil
}

// SetPersonalModelKey 写入本人官方 Key，不调用厂商 API。
func (r *Registry) SetPersonalModelKey(ctx context.Context, request SetCredentialRequest) (CredentialStatus, error) {
	userID, err := r.personalProviderUser(ctx)
	if err != nil {
		return CredentialStatus{}, err
	}
	provider, ok := lookupPersonalProvider(request.GatewayID)
	if !ok || !validManagedSecret(request.APIKey) || request.ExpectedRevision >= math.MaxInt64 {
		return CredentialStatus{}, ErrInvalid
	}
	gateway, err := r.getOrCreatePersonalProviderGateway(ctx, provider)
	if err != nil {
		return CredentialStatus{}, err
	}
	return r.saveUserCredential(ctx, userID, gateway, request)
}

// DeletePersonalModelKey 撤销本人授权，删除前冻结的全部版本也随之失效。
func (r *Registry) DeletePersonalModelKey(ctx context.Context, request DeleteCredentialRequest) (CredentialStatus, error) {
	userID, err := r.personalProviderUser(ctx)
	if err != nil {
		return CredentialStatus{}, err
	}
	if !IsPersonalProviderGateway(request.GatewayID) || request.ExpectedRevision == 0 || request.ExpectedRevision >= math.MaxInt64 {
		return CredentialStatus{}, ErrInvalid
	}
	if _, err := r.getPersonalProviderGateway(ctx, request.GatewayID); err != nil {
		return CredentialStatus{}, err
	}
	value, err := r.repository.DeleteCredential(ctx, userID, request.GatewayID, request.ExpectedRevision, r.now().UTC())
	if err != nil {
		return CredentialStatus{}, err
	}
	return status(value), nil
}
