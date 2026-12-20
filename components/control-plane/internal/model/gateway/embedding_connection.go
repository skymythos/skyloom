package llmgateway

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"regexp"
	"strings"
)

// EmbeddingCredentialInput 保留旧 APIKey Bearer 合同；HeaderValue 为完整原始值。
type EmbeddingCredentialInput struct {
	APIKey           string `json:"apiKey,omitempty"`
	HeaderKey        string `json:"headerKey,omitempty"`
	HeaderValue      string `json:"headerValue,omitempty"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

// SaveEmbeddingConnectionRequest 把连接与凭据的 CAS 合并为一次提交。
type SaveEmbeddingConnectionRequest struct {
	Gateway          Gateway                   `json:"gateway"`
	SourceGatewayID  string                    `json:"sourceGatewayId,omitempty"`
	ExpectedRevision uint64                    `json:"expectedRevision"`
	Credential       *EmbeddingCredentialInput `json:"credential,omitempty"`
}
type EmbeddingConnectionResult struct {
	Gateway    Gateway                  `json:"gateway"`
	Credential PlatformCredentialStatus `json:"credential"`
}
type embeddingConnectionRepository interface {
	SaveEmbeddingConnection(context.Context, Gateway, uint64, *encryptedPlatformCredential, uint64, bool) (Gateway, encryptedPlatformCredential, error)
}

func (r *Registry) requireMutableGateway(ctx context.Context, id string) error {
	if IsPersonalProviderGateway(id) {
		return ErrInvalid
	}
	current, err := r.repository.GetGateway(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if current.Source == GatewaySourceBuiltin {
		return ErrInvalid
	}
	return nil
}

func credentialAuthMode(value encryptedPlatformCredential) string {
	if value.AuthMode == "" {
		return "bearer"
	}
	return value.AuthMode
}
func platformAuthAAD(value encryptedPlatformCredential) []byte {
	aad := platformCredentialAAD(value.GatewayID, value.Revision)
	if credentialAuthMode(value) == "header" {
		return append(aad, []byte("\x00header\x00"+value.HeaderKey)...)
	}
	return aad
}

func hasEmbeddingCredential(input EmbeddingCredentialInput) bool {
	return input.APIKey != "" || input.HeaderKey != "" || input.HeaderValue != ""
}
func validCredentialValue(value string) bool {
	if value == "" || len(value) > 16<<10 {
		return false
	}
	for _, char := range value {
		if char < 32 || char == 127 {
			return false
		}
	}
	return true
}
func embeddingAuth(input EmbeddingCredentialInput) (string, string, string, error) {
	if input.APIKey != "" {
		return embeddingBearerAuth(input)
	}
	key := http.CanonicalHeaderKey(input.HeaderKey)
	if !validAuthHeader(key) || !validCredentialValue(input.HeaderValue) {
		return "", "", "", ErrInvalid
	}
	return "header", key, input.HeaderValue, nil
}
func embeddingBearerAuth(input EmbeddingCredentialInput) (string, string, string, error) {
	if input.HeaderKey != "" || input.HeaderValue != "" || strings.TrimSpace(input.APIKey) != input.APIKey || !validCredentialValue(input.APIKey) {
		return "", "", "", ErrInvalid
	}
	return "bearer", "Authorization", "Bearer " + input.APIKey, nil
}

var authHeaderPattern = regexp.MustCompile("^[!#$%&'*+.^_`|~0-9A-Za-z-]{1,128}$")

func validAuthHeader(key string) bool {
	if !authHeaderPattern.MatchString(key) {
		return false
	}
	switch strings.ToLower(key) {
	case "host", "content-length", "content-type", "connection", "transfer-encoding", "te", "trailer", "upgrade", "proxy-authorization", "proxy-authenticate", "accept-encoding", "expect":
		return false
	}
	return true
}
func (r *Registry) encryptEmbeddingCredential(ctx context.Context, gateway Gateway, input EmbeddingCredentialInput) (encryptedPlatformCredential, error) {
	mode, key, value, err := embeddingAuth(input)
	if err != nil {
		return encryptedPlatformCredential{}, err
	}
	if mode == "bearer" {
		value = input.APIKey
		key = ""
	}
	credential := encryptedPlatformCredential{GatewayID: gateway.ID, AuthMode: mode, HeaderKey: key, Configured: true, Revision: input.ExpectedRevision + 1, UpdatedAt: r.now().UTC()}
	credential.Ciphertext, credential.WrappedDEK, err = r.encryptBoundGateway(ctx, gateway, value, platformAuthAAD(credential))
	credential.KeyVersion = r.keys.Version()
	return credential, err
}
func (r *Registry) platformEmbeddingAuth(ctx context.Context, gateway Gateway, revision uint64) (encryptedPlatformCredential, string, string, error) {
	value, err := r.repository.GetPlatformCredential(ctx, gateway.ID, revision)
	if err = unavailableUnlessConfigured(err, value.Configured); err != nil {
		return value, "", "", err
	}
	secret, err := r.decryptBoundGateway(ctx, gateway, value.Ciphertext, value.WrappedDEK, value.KeyVersion, platformAuthAAD(value))
	if err != nil {
		return value, "", "", err
	}
	if credentialAuthMode(value) == "header" {
		if !validAuthHeader(value.HeaderKey) {
			return value, "", "", ErrSecretUnavailable
		}
		return value, value.HeaderKey, secret, nil
	}
	return value, "Authorization", "Bearer " + secret, nil
}
func (r *Registry) embeddingRequestAuth(ctx context.Context, id, baseURL string, input EmbeddingCredentialInput) (string, string, string, error) {
	gateway, baseURL, err := r.embeddingRequestTarget(ctx, id, baseURL, input)
	if err != nil {
		return "", "", "", err
	}
	if validateBaseURL(baseURL) != nil {
		return "", "", "", ErrInvalid
	}
	if hasEmbeddingCredential(input) {
		_, key, value, authErr := embeddingAuth(input)
		return baseURL, key, value, authErr
	}
	if gateway.ID == "" || !sameEmbeddingURL(baseURL, gateway.BaseURL) {
		return "", "", "", ErrSecretUnavailable
	}
	_, key, value, err := r.platformEmbeddingAuth(ctx, gateway, 0)
	return baseURL, key, value, err
}
func sameEmbeddingURL(a, b string) bool {
	return strings.TrimRight(a, "/") == strings.TrimRight(b, "/")
}
func (r *Registry) embeddingRequestTarget(ctx context.Context, id, baseURL string, input EmbeddingCredentialInput) (Gateway, string, error) {
	if id == "" {
		return Gateway{}, baseURL, nil
	}
	gateway, err := r.getGatewayKind(ctx, id, GatewayKindEmbedding)
	if err != nil {
		return Gateway{}, "", err
	}
	if gateway.Source != GatewaySourceBuiltin {
		return gateway, baseURL, nil
	}
	if hasEmbeddingCredential(input) || baseURL != "" && !sameEmbeddingURL(baseURL, gateway.BaseURL) {
		return Gateway{}, "", ErrInvalid
	}
	if err = r.requireBuiltinEmbeddingConfigured(gateway); err != nil {
		return Gateway{}, "", err
	}
	return gateway, gateway.BaseURL, nil
}
func (r *Registry) embeddingHTTPClient() *http.Client {
	client := *r.httpClient
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &client
}

// DiscoverEmbeddingModels 只用显式凭据、绑定到相同地址的已保存凭据或引用平台 LLM Gateway 凭据请求目录。
func (r *Registry) DiscoverEmbeddingModels(ctx context.Context, request DiscoverModelsRequest) ([]DiscoveredModel, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	baseURL, key, value, err := r.resolveEmbeddingSourceOrRequestAuth(ctx, request.GatewayID, request.SourceGatewayID, request.BaseURL, EmbeddingCredentialInput{APIKey: request.APIKey, HeaderKey: request.HeaderKey, HeaderValue: request.HeaderValue})
	if err != nil {
		return nil, err
	}
	endpoint, err := modelCatalogURL(baseURL)
	if err != nil {
		return nil, err
	}
	upstream, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, ErrInvalid
	}
	upstream.Header.Set(key, value)
	upstream.Header.Set("Accept", "application/json")
	response, err := r.embeddingHTTPClient().Do(upstream)
	diag := upstreamDiagnostic{Operation: "embedding_discover_models", GatewayID: request.GatewayID, SourceGatewayID: request.SourceGatewayID, Endpoint: endpoint}
	if checkErr := r.checkUpstreamResponse(ctx, response, err, diag, ErrDiscoveryUnauthorized, ErrDiscoveryFailed); checkErr != nil {
		if response != nil {
			_ = response.Body.Close()
		}
		return nil, checkErr
	}
	defer func() { _ = response.Body.Close() }()
	models, err := decodeModelCatalog(response.Body, endpoint)
	if err != nil {
		diag.Reason = "invalid_payload"
		diag.Status = response.StatusCode
		diag.RequestID = safeUpstreamRequestID(response.Header)
		r.logUpstreamFailure(ctx, diag)
		return nil, err
	}
	return models, nil
}

// SaveEmbeddingConnection 探测新增或变更模型；地址/凭据变更探测全部模型，再原子提交两个 revision。
func (r *Registry) SaveEmbeddingConnection(ctx context.Context, request SaveEmbeddingConnectionRequest) (EmbeddingConnectionResult, error) {
	if err := requireAdmin(ctx); err != nil {
		return EmbeddingConnectionResult{}, err
	}
	request, rawSourceSecret, err := r.resolveEmbeddingSourceSaveRequest(ctx, request)
	if err != nil {
		return EmbeddingConnectionResult{}, err
	}
	gateway, current, err := r.prepareEmbeddingConnection(ctx, request)
	if err != nil {
		return EmbeddingConnectionResult{}, err
	}
	var input EmbeddingCredentialInput
	var encrypted *encryptedPlatformCredential
	var credentialExpected uint64
	if gateway.SourceGatewayID != "" {
		input, encrypted, credentialExpected, err = r.prepareEmbeddingSourceCredential(ctx, current, gateway, rawSourceSecret, request.Credential)
	} else {
		input, encrypted, credentialExpected, err = r.prepareEmbeddingCredential(ctx, gateway, request.Credential)
	}
	if err != nil {
		return EmbeddingConnectionResult{}, err
	}
	if err = r.probeEmbeddingConnection(ctx, current, gateway, input); err != nil {
		return EmbeddingConnectionResult{}, err
	}
	repository, ok := r.repository.(embeddingConnectionRepository)
	if !ok {
		return EmbeddingConnectionResult{}, ErrInvalid
	}
	unchanged := current.Revision > 0 && sameGatewayConfiguration(current, gateway)
	saved, credential, err := repository.SaveEmbeddingConnection(ctx, gateway, request.ExpectedRevision, encrypted, credentialExpected, unchanged)
	if err != nil {
		return EmbeddingConnectionResult{}, err
	}
	return EmbeddingConnectionResult{Gateway: saved, Credential: platformStatus(credential)}, nil
}
func (r *Registry) prepareEmbeddingConnection(ctx context.Context, request SaveEmbeddingConnectionRequest) (Gateway, Gateway, error) {
	request.Gateway.Kind = GatewayKindEmbedding
	gateway, err := normalizeGateway(request.Gateway)
	if err != nil {
		return Gateway{}, Gateway{}, err
	}
	if gateway.Source != GatewaySourceCustom || validateGateway(gateway) != nil {
		return Gateway{}, Gateway{}, ErrInvalid
	}
	if err = r.requireMutableGateway(ctx, gateway.ID); err != nil {
		return Gateway{}, Gateway{}, err
	}
	current, getErr := r.repository.GetGateway(ctx, gateway.ID)
	if getErr != nil && !errors.Is(getErr, ErrNotFound) {
		return Gateway{}, Gateway{}, getErr
	}
	if current.Revision != request.ExpectedRevision {
		return Gateway{}, Gateway{}, ErrRevisionConflict
	}
	return gateway, current, nil
}
func (r *Registry) prepareEmbeddingCredential(ctx context.Context, gateway Gateway, request *EmbeddingCredentialInput) (EmbeddingCredentialInput, *encryptedPlatformCredential, uint64, error) {
	input := EmbeddingCredentialInput{}
	if request != nil {
		input = *request
	}
	if hasEmbeddingCredential(input) {
		value, err := r.encryptEmbeddingCredential(ctx, gateway, input)
		return input, &value, input.ExpectedRevision, err
	}
	value, _, _, err := r.platformEmbeddingAuth(ctx, gateway, 0)
	if err != nil {
		return input, nil, 0, err
	}
	if request != nil && input.ExpectedRevision != value.Revision {
		return input, nil, 0, ErrRevisionConflict
	}
	return input, nil, value.Revision, nil
}
func (r *Registry) probeEmbeddingConnection(ctx context.Context, current Gateway, gateway Gateway, input EmbeddingCredentialInput) error {
	for _, model := range gateway.Models {
		// 自定义连接只有一个受信任地址，拒绝模型层覆盖绕过保存前探测。
		if model.BaseURL != "" && !sameEmbeddingURL(model.BaseURL, gateway.BaseURL) {
			return ErrInvalid
		}
		// 同地址复用旧授权时，保留未变化的旧模型供默认选择迁移，已下架旧模型不阻塞加入新模型。
		if !hasEmbeddingCredential(input) && sameEmbeddingURL(current.BaseURL, gateway.BaseURL) && reflect.DeepEqual(current.Models[model.ModelID], model) {
			continue
		}
		probe, err := r.ProbeEmbedding(ctx, ProbeEmbeddingRequest{GatewayID: current.ID, BaseURL: gateway.BaseURL, ModelID: model.ModelID, APIKey: input.APIKey, HeaderKey: input.HeaderKey, HeaderValue: input.HeaderValue})
		if err != nil {
			return err
		}
		if probe.Dimension != model.EmbeddingDimension {
			return ErrInvalid
		}
	}
	return nil
}
func sameGatewayConfiguration(a, b Gateway) bool {
	a.Revision = 0
	b.Revision = 0
	if len(a.Protocols) == 0 {
		a.Protocols = nil
	}
	if len(b.Protocols) == 0 {
		b.Protocols = nil
	}
	return reflect.DeepEqual(a, b)
}

func (r *Registry) requireBuiltinEmbeddingConfigured(gateway Gateway) error {
	if gateway.Source != GatewaySourceBuiltin {
		return nil
	}
	r.builtinMu.RLock()
	configuredURL := r.builtinBaseURL
	r.builtinMu.RUnlock()
	if configuredURL != gateway.BaseURL {
		return ErrSecretUnavailable
	}
	return nil
}

// resolveLLMDiscoveryCredential 阻止 LLM 旧入口读取 Embedding 凭据，复用只限同一地址快照。
func (r *Registry) resolveLLMDiscoveryCredential(ctx context.Context, id, baseURL string) (string, error) {
	gateway, err := r.getGatewayKind(ctx, id, GatewayKindLLM)
	if err != nil {
		return "", err
	}
	if !sameEmbeddingURL(baseURL, gateway.BaseURL) {
		return "", ErrSecretUnavailable
	}
	credential, err := r.repository.GetPlatformCredential(ctx, id, 0)
	if err = unavailableUnlessConfigured(err, credential.Configured); err != nil {
		return "", err
	}
	return r.decryptBoundGateway(ctx, gateway, credential.Ciphertext, credential.WrappedDEK, credential.KeyVersion, platformAuthAAD(credential))
}
