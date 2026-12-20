// Package llmgateway separates the administrator-managed Gateway Catalog from
// per-user model-consumption credentials.
package llmgateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/resilience"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

type Config struct {
	Path          string
	EncryptionKey []byte
}
type Registry struct {
	builtinMu         sync.RWMutex
	builtinBaseURL    string
	repository        Repository
	keys              KeyProvider
	now               func() time.Time
	httpClient        *http.Client
	logger            *slog.Logger
	workspaceDefaults WorkspaceDefaults
	authority         CredentialAuthority
	discoveryFlight   resilience.Singleflight[string, []DiscoveredModel]
}

// New is retained for legacy unit tests that exercise the isolated file
// repository. Production must compose NewService with PostgresRepository.
// Deprecated: use NewService with NewPostgresRepository.
func New(config Config) (*Registry, error) {
	if !filepath.IsAbs(config.Path) {
		return nil, fmt.Errorf("%w: registry path must be absolute", ErrInvalid)
	}
	keys, err := NewAESKeyProvider("local-v1", config.EncryptionKey)
	if err != nil {
		return nil, err
	}
	repo, err := NewFileRepository(config.Path)
	if err != nil {
		return nil, err
	}
	return NewService(repo, keys), nil
}
func NewService(repository Repository, keys KeyProvider) *Registry {
	return &Registry{repository: repository, keys: keys, now: time.Now, logger: slog.Default(), httpClient: safehttp.NewWithHeaderTimeout(10*time.Second, 10*time.Second, true)}
}

// DiscoverModels queries the OpenAI-compatible model catalog without exposing
// the credential to the browser. An explicit key is transient; when omitted,
// the currently encrypted platform credential is used.
func (r *Registry) DiscoverModels(ctx context.Context, request DiscoverModelsRequest) ([]DiscoveredModel, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	if err := validateDiscoverModelsRequest(&request); err != nil {
		return nil, err
	}
	endpoint, err := modelCatalogURL(request.BaseURL)
	if err != nil {
		return nil, err
	}
	secret := request.APIKey
	if secret == "" {
		if request.GatewayID == "" {
			return nil, ErrSecretUnavailable
		}
		secret, err = r.resolveLLMDiscoveryCredential(ctx, request.GatewayID, request.BaseURL)
		if err != nil {
			return nil, err
		}
	}
	key := discoveryFlightKey(request.GatewayID, endpoint, request.CatalogType, secret)
	models, _, err := r.discoveryFlight.Do(ctx, key, func(flightCtx context.Context) ([]DiscoveredModel, error) {
		return fetchModelCatalog(flightCtx, r, request.GatewayID, endpoint, secret, request.CatalogType)
	})
	if err != nil {
		return nil, err
	}
	return cloneDiscoveredModels(models), nil
}

func (r *Registry) ProbeEmbedding(ctx context.Context, request ProbeEmbeddingRequest) (EmbeddingProbeResult, error) {
	if err := requireAdmin(ctx); err != nil {
		return EmbeddingProbeResult{}, err
	}
	request.GatewayID, request.SourceGatewayID, request.BaseURL, request.ModelID = strings.TrimSpace(request.GatewayID), strings.TrimSpace(request.SourceGatewayID), strings.TrimSpace(request.BaseURL), strings.TrimSpace(request.ModelID)
	if request.GatewayID != "" && !idPattern.MatchString(request.GatewayID) || !modelIDPattern.MatchString(request.ModelID) || strings.TrimSpace(request.APIKey) != request.APIKey || len(request.APIKey) > 16<<10 {
		return EmbeddingProbeResult{}, ErrInvalid
	}
	baseURL, headerKey, headerValue, err := r.resolveEmbeddingSourceOrRequestAuth(ctx, request.GatewayID, request.SourceGatewayID, request.BaseURL, EmbeddingCredentialInput{APIKey: request.APIKey, HeaderKey: request.HeaderKey, HeaderValue: request.HeaderValue})
	if err != nil {
		return EmbeddingProbeResult{}, err
	}
	endpoint, err := openAIEndpointURL(baseURL, "embeddings")
	if err != nil {
		return EmbeddingProbeResult{}, err
	}
	payload, _ := json.Marshal(map[string]any{"model": request.ModelID, "input": "fusion embedding gateway readiness probe"})
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return EmbeddingProbeResult{}, ErrInvalid
	}
	httpRequest.Header.Set(headerKey, headerValue)
	httpRequest.Header.Set("Content-Type", "application/json")
	response, err := r.embeddingHTTPClient().Do(httpRequest)
	diag := upstreamDiagnostic{Operation: "embedding_probe", GatewayID: request.GatewayID, SourceGatewayID: request.SourceGatewayID, ModelID: request.ModelID, Endpoint: endpoint}
	if checkErr := r.checkUpstreamResponse(ctx, response, err, diag, ErrDiscoveryUnauthorized, ErrEmbeddingProbeFailed); checkErr != nil {
		if response != nil {
			_ = response.Body.Close()
		}
		return EmbeddingProbeResult{}, checkErr
	}
	defer response.Body.Close()
	var decoded struct {
		Data []struct {
			Embedding []float64 `json:"embedding"`
		} `json:"data"`
	}
	if err = json.NewDecoder(io.LimitReader(response.Body, 8<<20)).Decode(&decoded); err != nil || len(decoded.Data) == 0 || len(decoded.Data[0].Embedding) == 0 {
		diag.Reason = "invalid_payload"
		diag.Status = response.StatusCode
		diag.RequestID = safeUpstreamRequestID(response.Header)
		r.logUpstreamFailure(ctx, diag)
		return EmbeddingProbeResult{}, ErrEmbeddingProbeFailed
	}
	return EmbeddingProbeResult{ModelID: request.ModelID, Dimension: len(decoded.Data[0].Embedding)}, nil
}

func (r *Registry) resolveCurrentPlatformCredential(ctx context.Context, gatewayID string) (string, error) {
	credential, err := r.repository.GetPlatformCredential(ctx, gatewayID, 0)
	if errors.Is(err, ErrNotFound) || err == nil && !credential.Configured {
		return "", ErrSecretUnavailable
	}
	if err != nil {
		return "", err
	}
	return r.decryptPlatformCredential(ctx, credential)
}

func (r *Registry) Save(ctx context.Context, request SaveRequest) (Gateway, error) {
	request.Gateway.Kind = GatewayKindLLM
	return r.saveKind(ctx, request, GatewayKindLLM)
}

func (r *Registry) SaveEmbedding(ctx context.Context, request SaveRequest) (Gateway, error) {
	request.Gateway.Kind = GatewayKindEmbedding
	return r.saveKind(ctx, request, GatewayKindEmbedding)
}

func (r *Registry) saveKind(ctx context.Context, request SaveRequest, kind GatewayKind) (Gateway, error) {
	if err := requireAdmin(ctx); err != nil {
		return Gateway{}, err
	}
	if IsPersonalProviderGateway(request.Gateway.ID) {
		return Gateway{}, ErrInvalid
	}
	if err := r.preserveGatewayEnabled(ctx, &request); err != nil {
		return Gateway{}, err
	}
	normalized, err := normalizeGateway(request.Gateway)
	if err != nil {
		return Gateway{}, err
	}
	if !validCatalogType(normalized.CatalogType) || kind == GatewayKindEmbedding && normalized.CatalogType != "" {
		return Gateway{}, ErrInvalid
	}
	if err = validateGateway(normalized); err != nil {
		return Gateway{}, err
	}
	if normalized.Source != GatewaySourceCustom {
		return Gateway{}, ErrInvalid
	}
	if err = r.requireMutableGateway(ctx, normalized.ID); err != nil {
		return Gateway{}, err
	}
	if kind == GatewayKindEmbedding && request.ExpectedRevision == 0 {
		existing, listErr := r.repository.ListGateways(ctx)
		if listErr != nil {
			return Gateway{}, listErr
		}
		for _, gateway := range existing {
			if gateway.Kind == kind && gateway.Source == normalized.Source && gateway.ID != normalized.ID {
				return Gateway{}, ErrGatewayAlreadyConfigured
			}
		}
	}
	return r.repository.SaveGateway(ctx, normalized, request.ExpectedRevision)
}
func (r *Registry) GetAdmin(ctx context.Context, id string) (Gateway, error) {
	return r.getAdminKind(ctx, id, GatewayKindLLM)
}

func (r *Registry) GetEmbeddingAdmin(ctx context.Context, id string) (Gateway, error) {
	return r.getAdminKind(ctx, id, GatewayKindEmbedding)
}

func (r *Registry) getAdminKind(ctx context.Context, id string, kind GatewayKind) (Gateway, error) {
	if err := requireAdmin(ctx); err != nil {
		return Gateway{}, err
	}
	if !idPattern.MatchString(id) {
		return Gateway{}, ErrInvalid
	}
	gateway, err := r.repository.GetGateway(ctx, id)
	if err != nil {
		return Gateway{}, err
	}
	if gateway.Kind != kind {
		return Gateway{}, ErrNotFound
	}
	return gateway, nil
}
func (r *Registry) ListAdmin(ctx context.Context) ([]Gateway, error) {
	return r.listAdminKind(ctx, GatewayKindLLM)
}

func (r *Registry) ListEmbeddingAdmin(ctx context.Context) ([]Gateway, error) {
	return r.listAdminKind(ctx, GatewayKindEmbedding)
}

func (r *Registry) listAdminKind(ctx context.Context, kind GatewayKind) ([]Gateway, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	gateways, err := r.repository.ListGateways(ctx)
	if err != nil {
		return nil, err
	}
	return filterGateways(gateways, kind), nil
}
func (r *Registry) ListAvailable(ctx context.Context) ([]AvailableGateway, error) {
	if err := requireMember(ctx); err != nil {
		return nil, err
	}
	values, err := r.repository.ListGateways(ctx)
	if err != nil {
		return nil, err
	}
	return filterAvailableGateways(values), nil
}

func (r *Registry) StatusCurrent(ctx context.Context, gatewayID string) ([]CredentialStatus, error) {
	userID, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	if gatewayID != "" && !idPattern.MatchString(gatewayID) {
		return nil, ErrInvalid
	}
	workspaceByID, err := r.workspaceFallbackCredentials(ctx, userID)
	if err != nil {
		return nil, err
	}
	gateways, err := r.repository.ListGateways(ctx)
	if err != nil {
		return nil, err
	}
	credentials, err := r.repository.ListCredentials(ctx, userID)
	if err != nil {
		return nil, err
	}
	byID := map[string]encryptedCredential{}
	for _, c := range credentials {
		byID[c.GatewayID] = c
	}
	values := []CredentialStatus{}
	for _, g := range gateways {
		if g.Kind != GatewayKindLLM || (gatewayID != "" && g.ID != gatewayID) {
			continue
		}
		values = append(values, currentGatewayCredentialStatus(g, byID[g.ID], workspaceByID[g.ID]))
	}
	if gatewayID != "" && len(values) == 0 {
		return nil, ErrNotFound
	}
	return values, nil
}

func (r *Registry) statusPlatformKind(ctx context.Context, gatewayID string, kind GatewayKind) ([]PlatformCredentialStatus, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	if gatewayID != "" && !idPattern.MatchString(gatewayID) {
		return nil, ErrInvalid
	}
	gateways, err := r.repository.ListGateways(ctx)
	if err != nil {
		return nil, err
	}
	credentials, err := r.repository.ListPlatformCredentials(ctx)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]encryptedPlatformCredential, len(credentials))
	for _, credential := range credentials {
		byID[credential.GatewayID] = credential
	}
	values := make([]PlatformCredentialStatus, 0, len(gateways))
	for _, gateway := range gateways {
		if gateway.Kind != kind {
			continue
		}
		if gatewayID != "" && gateway.ID != gatewayID {
			continue
		}
		if credential, ok := byID[gateway.ID]; ok {
			value := platformStatus(credential)
			value.NeedsReauthorization = credential.Configured && !bindingMatches(gateway, credential.Ciphertext)
			value.Configured = value.Configured && !value.NeedsReauthorization
			values = append(values, value)
		} else {
			values = append(values, PlatformCredentialStatus{GatewayID: gateway.ID})
		}
	}
	if gatewayID != "" && len(values) == 0 {
		return nil, ErrNotFound
	}
	return values, nil
}

func (r *Registry) setWorkspaceKind(ctx context.Context, request SetWorkspaceCredentialRequest, kind GatewayKind) (WorkspaceCredentialStatus, error) {
	if err := requireWorkspaceAdmin(ctx, request.WorkspaceID); err != nil {
		return WorkspaceCredentialStatus{}, err
	}
	if err := r.authorizeWorkspaceCredentials(ctx, request.WorkspaceID); err != nil {
		return WorkspaceCredentialStatus{}, err
	}
	request.WorkspaceID, request.GatewayID = strings.TrimSpace(request.WorkspaceID), strings.TrimSpace(request.GatewayID)
	if !validWorkspaceID(request.WorkspaceID) || !idPattern.MatchString(request.GatewayID) || strings.TrimSpace(request.APIKey) != request.APIKey || request.APIKey == "" || len(request.APIKey) > 16<<10 {
		return WorkspaceCredentialStatus{}, ErrInvalid
	}
	if _, err := r.getGatewayKind(ctx, request.GatewayID, kind); err != nil {
		return WorkspaceCredentialStatus{}, err
	}
	revision := request.ExpectedRevision + 1
	aad := workspaceCredentialAAD(request.WorkspaceID, request.GatewayID, revision)
	ciphertext, wrapped, err := r.encryptBound(ctx, request.GatewayID, request.APIKey, aad)
	if err != nil {
		return WorkspaceCredentialStatus{}, err
	}
	value, err := r.repository.SaveWorkspaceCredential(ctx, encryptedWorkspaceCredential{WorkspaceID: request.WorkspaceID, GatewayID: request.GatewayID, Ciphertext: ciphertext, WrappedDEK: wrapped, KeyVersion: r.keys.Version(), Configured: true, Revision: revision, UpdatedAt: r.now().UTC()}, request.ExpectedRevision)
	if err != nil {
		return WorkspaceCredentialStatus{}, err
	}
	return workspaceStatus(value), nil
}

func (r *Registry) statusWorkspaceKind(ctx context.Context, workspaceID, gatewayID string, kind GatewayKind) ([]WorkspaceCredentialStatus, error) {
	if err := requireWorkspaceAdmin(ctx, workspaceID); err != nil {
		return nil, err
	}
	workspaceID, gatewayID = strings.TrimSpace(workspaceID), strings.TrimSpace(gatewayID)
	if !validWorkspaceID(workspaceID) || gatewayID != "" && !idPattern.MatchString(gatewayID) {
		return nil, ErrInvalid
	}
	gateways, err := r.repository.ListGateways(ctx)
	if err != nil {
		return nil, err
	}
	credentials, err := r.repository.ListWorkspaceCredentials(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]encryptedWorkspaceCredential, len(credentials))
	for _, credential := range credentials {
		byID[credential.GatewayID] = credential
	}
	values := make([]WorkspaceCredentialStatus, 0, len(gateways))
	for _, gateway := range gateways {
		if gateway.Kind != kind {
			continue
		}
		if gatewayID != "" && gateway.ID != gatewayID {
			continue
		}
		if credential, ok := byID[gateway.ID]; ok {
			value := workspaceStatus(credential)
			value.NeedsReauthorization = credential.Configured && !bindingMatches(gateway, credential.Ciphertext)
			value.Configured = value.Configured && !value.NeedsReauthorization
			values = append(values, value)
		} else {
			values = append(values, WorkspaceCredentialStatus{WorkspaceID: workspaceID, GatewayID: gateway.ID, Source: CredentialSourceUnknown})
		}
	}
	if gatewayID != "" && len(values) == 0 {
		return nil, ErrNotFound
	}
	return values, nil
}

func (r *Registry) ConfigureDeveloperAgentCLIProfile(ctx context.Context, request ConfigureDeveloperAgentCLIProfileRequest) (DeveloperAgentCLIProfile, error) {
	if err := requireAdmin(ctx); err != nil {
		return DeveloperAgentCLIProfile{}, err
	}
	principal, _ := identity.PrincipalFromContext(ctx)
	if !validCLIProfileRequest(&request) {
		return DeveloperAgentCLIProfile{}, ErrInvalid
	}
	descriptor, registered := agentruntime.Lookup(request.CLIID)
	if !registered {
		return DeveloperAgentCLIProfile{}, ErrInvalid
	}
	if !request.Enabled && (request.GatewayID == "" || request.Model == "") {
		profiles, listErr := r.repository.ListDeveloperAgentCLIProfiles(ctx)
		if listErr != nil {
			return DeveloperAgentCLIProfile{}, listErr
		}
		fillDisabledCLIProfileDefaults(&request, profiles)
	}
	if request.Enabled && (!idPattern.MatchString(request.GatewayID) || !modelNamePattern.MatchString(request.Model)) {
		return DeveloperAgentCLIProfile{}, ErrInvalid
	}
	if !developerCLIProfileBindingValid(request.Enabled, ModelRef{GatewayID: request.GatewayID, Model: request.Model}) {
		return DeveloperAgentCLIProfile{}, ErrInvalid
	}
	// 禁用必须能关闭已经失效的配置；模型和凭据只在启用时校验。
	if request.Enabled {
		gateway, err := r.getEnabledGateway(ctx, request.GatewayID, GatewayKindLLM)
		if err != nil {
			return DeveloperAgentCLIProfile{}, err
		}
		model, exists := gateway.Models[request.Model]
		if !exists || !developerAgentCLIModelSupported(request.CLIID, model) {
			return DeveloperAgentCLIProfile{}, ErrInvalid
		}
	}
	value := buildDeveloperCLIProfileValue(request.CLIID, descriptor.DisplayName, descriptor.ModelProtocols, request, principal.SubjectID, r.now().UTC())
	r.decorateDeveloperAgentCLIProfile(ctx, &value)
	saved, err := r.repository.SaveDeveloperAgentCLIProfile(ctx, value, request.ExpectedRevision)
	if err != nil {
		return DeveloperAgentCLIProfile{}, err
	}
	applyDeveloperCLIProfileMeta(&saved, descriptor.DisplayName, descriptor.ModelProtocols)
	r.decorateDeveloperAgentCLIProfile(ctx, &saved)
	return saved, nil
}

func (r *Registry) ResolveForUser(ctx context.Context, userID string, reference ModelRef) (ResolvedModel, error) {
	if err := resolveGatewayModelEntry(userID, reference); err != nil {
		return ResolvedModel{}, err
	}
	principal, authenticated := identity.PrincipalFromContext(ctx)
	if !authenticated || principal.SubjectID != userID {
		return ResolvedModel{}, ErrForbidden
	}
	gateway, err := r.userExecutionGateway(ctx, userID, reference.GatewayID)
	if err != nil {
		return ResolvedModel{}, err
	}
	model, ok := gateway.Models[reference.Model]
	if !ok {
		return ResolvedModel{}, ErrNotFound
	}
	workspaceID := WorkspaceModelScopeFromContext(ctx)
	if err := r.authorizeNewWorkspaceModel(ctx, workspaceID, reference); err != nil {
		return ResolvedModel{}, err
	}
	credential, err := r.repository.GetCredential(ctx, userID, gateway.ID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return ResolvedModel{}, err
	}
	if err == nil && credential.Configured {
		secret, decryptErr := r.decryptBoundGateway(ctx, gateway, credential.Ciphertext, credential.WrappedDEK, credential.KeyVersion, credentialAAD(userID, gateway.ID, credential.Revision))
		if decryptErr != nil {
			return ResolvedModel{}, decryptErr
		}
		return resolvedModel(gateway, model, reference.Model, credential.Revision, CredentialSourceUser, secret), nil
	}
	if IsPersonalProviderGateway(gateway.ID) {
		return ResolvedModel{}, ErrSecretUnavailable
	}
	return r.resolveUserWorkspaceFallback(ctx, principal, workspaceID, gateway, model, reference.Model)
}
