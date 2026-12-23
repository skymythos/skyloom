package llmgateway

import (
	"context"
	"errors"
	"strings"
)

func effectiveEmbeddingSourceGatewayID(request SaveEmbeddingConnectionRequest) (string, error) {
	top := strings.TrimSpace(request.SourceGatewayID)
	nested := strings.TrimSpace(request.Gateway.SourceGatewayID)
	if top != "" && nested != "" && top != nested {
		return "", ErrInvalid
	}
	if top != "" {
		return top, nil
	}
	return nested, nil
}

func (r *Registry) resolveLLMSourceForEmbedding(ctx context.Context, sourceGatewayID string) (baseURL, headerKey, headerValue, rawSecret string, err error) {
	sourceGatewayID = strings.TrimSpace(sourceGatewayID)
	if !idPattern.MatchString(sourceGatewayID) {
		return "", "", "", "", ErrInvalid
	}
	source, err := r.getGatewayKind(ctx, sourceGatewayID, GatewayKindLLM)
	if err != nil {
		return "", "", "", "", err
	}
	if !gatewayEnabled(source) {
		return "", "", "", "", ErrGatewayDisabled
	}
	if validateBaseURL(source.BaseURL) != nil {
		return "", "", "", "", ErrInvalid
	}
	secret, err := r.resolveCurrentPlatformCredential(ctx, source.ID)
	if err != nil {
		return "", "", "", "", err
	}
	return source.BaseURL, "Authorization", "Bearer " + secret, secret, nil
}

func (r *Registry) resolveEmbeddingSourceOrRequestAuth(ctx context.Context, gatewayID, sourceGatewayID, baseURL string, input EmbeddingCredentialInput) (string, string, string, error) {
	sourceID := strings.TrimSpace(sourceGatewayID)
	if sourceID == "" {
		return r.embeddingRequestAuth(ctx, gatewayID, baseURL, input)
	}
	if hasEmbeddingCredential(input) {
		return "", "", "", ErrInvalid
	}
	resolvedURL, key, value, _, err := r.resolveLLMSourceForEmbedding(ctx, sourceID)
	return resolvedURL, key, value, err
}

func (r *Registry) resolveEmbeddingSourceSaveRequest(ctx context.Context, request SaveEmbeddingConnectionRequest) (SaveEmbeddingConnectionRequest, string, error) {
	sourceID, err := effectiveEmbeddingSourceGatewayID(request)
	if err != nil {
		return SaveEmbeddingConnectionRequest{}, "", err
	}
	if sourceID == "" {
		request.SourceGatewayID = ""
		request.Gateway.SourceGatewayID = ""
		return request, "", nil
	}
	if request.Credential != nil && hasEmbeddingCredential(*request.Credential) {
		return SaveEmbeddingConnectionRequest{}, "", ErrInvalid
	}
	baseURL, _, _, rawSecret, err := r.resolveLLMSourceForEmbedding(ctx, sourceID)
	if err != nil {
		return SaveEmbeddingConnectionRequest{}, "", err
	}
	request.SourceGatewayID = sourceID
	request.Gateway.SourceGatewayID = sourceID
	request.Gateway.BaseURL = baseURL
	return request, rawSecret, nil
}

func (r *Registry) resolveMissingSourceCredentialRevision(ctx context.Context, gatewayID string, expected uint64) error {
	if expected == 0 {
		return nil
	}
	latest, err := r.repository.GetPlatformCredential(ctx, gatewayID, 0)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	if latest.Revision != expected {
		return ErrRevisionConflict
	}
	return nil
}

func (r *Registry) prepareEmbeddingSourceCredential(ctx context.Context, current, gateway Gateway, rawSecret string, request *EmbeddingCredentialInput) (EmbeddingCredentialInput, *encryptedPlatformCredential, uint64, error) {
	var expected uint64
	if request != nil {
		expected = request.ExpectedRevision
	}
	existing, _, existingAuth, err := r.platformEmbeddingAuth(ctx, gateway, 0)
	if err == nil {
		if request != nil && expected != existing.Revision {
			return EmbeddingCredentialInput{}, nil, 0, ErrRevisionConflict
		}
		if isSourceCredentialUnchanged(current, gateway, existingAuth, rawSecret) {
			return EmbeddingCredentialInput{}, nil, existing.Revision, nil
		}
		expected = existing.Revision
	} else if !errors.Is(err, ErrSecretUnavailable) && !errors.Is(err, ErrNotFound) {
		return EmbeddingCredentialInput{}, nil, 0, err
	} else if revErr := r.resolveMissingSourceCredentialRevision(ctx, gateway.ID, expected); revErr != nil {
		return EmbeddingCredentialInput{}, nil, 0, revErr
	}

	input := EmbeddingCredentialInput{APIKey: rawSecret, ExpectedRevision: expected}
	encrypted, err := r.encryptEmbeddingCredential(ctx, gateway, input)
	if err != nil {
		return EmbeddingCredentialInput{}, nil, 0, err
	}
	return input, &encrypted, expected, nil
}

func isSourceCredentialUnchanged(current, gateway Gateway, existingAuth, rawSecret string) bool {
	return current.Revision > 0 && current.SourceGatewayID == gateway.SourceGatewayID && sameEmbeddingURL(current.BaseURL, gateway.BaseURL) && existingAuth == "Bearer "+rawSecret
}
