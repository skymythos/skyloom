// Package chatbridge 为受管数据面提供仅使用平台默认模型的内部聊天边界。
package chatbridge

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"github.com/google/uuid"
)

const (
	maxRequest  = 2 << 20
	maxResponse = 8 << 20
	// LightRAG document extraction can invoke the model for a long text block.
	// Keep this bounded while allowing that data-plane operation to finish.
	requestTimeout = 180 * time.Second
)

var (
	errInvalidConfig           = errors.New("invalid model bridge configuration")
	safeErrorIdentifierPattern = regexp.MustCompile(`\A[A-Za-z0-9._-]{1,64}\z`)
)

// PlatformModelResolver 只允许解析平台默认模型，不接受用户或工作区选择。
type PlatformModelResolver interface {
	ResolvePlatformAgentModel(context.Context) (llmgateway.ResolvedModel, error)
}

// Config 固定内部路径、模型别名与令牌；HealthPath 与 EmbeddingPath 为空时不开放对应端点。
type Config struct {
	Path                string
	ModelAlias          string
	HealthPath          string
	ModelInfoPath       string
	EmbeddingPath       string
	EmbeddingAlias      string
	EmbeddingDimensions int
	Token               string
	Models              PlatformModelResolver
	Embeddings          PlatformEmbeddingResolver
	BindEmbedding       EmbeddingBinder
	Client              *http.Client
	Logger              *slog.Logger
}

// Handler 每请求解析当前平台模型，不缓存密钥。
type Handler struct {
	path                string
	alias               string
	healthPath          string
	modelInfoPath       string
	embeddingPath       string
	embeddingAlias      string
	embeddingDimensions int
	token               string
	models              PlatformModelResolver
	embeddings          PlatformEmbeddingResolver
	bindEmbedding       EmbeddingBinder
	client              *http.Client
	logger              *slog.Logger
}

// New 创建内部模型桥；配置无效时返回错误，不解析平台模型。
func New(config Config) (*Handler, error) {
	config.Token = strings.TrimSpace(config.Token)
	if !validConfig(config) {
		return nil, errInvalidConfig
	}
	client := config.Client
	if client == nil {
		client = safehttp.NewWithHeaderTimeout(requestTimeout, requestTimeout, true)
	} else {
		client = safehttp.CloneWithTimeout(client, requestTimeout, true)
	}
	if config.Logger == nil {
		config.Logger = slog.Default()
	}
	return &Handler{
		path:                config.Path,
		alias:               config.ModelAlias,
		healthPath:          config.HealthPath,
		modelInfoPath:       config.ModelInfoPath,
		embeddingPath:       config.EmbeddingPath,
		embeddingAlias:      config.EmbeddingAlias,
		embeddingDimensions: config.EmbeddingDimensions,
		token:               config.Token,
		models:              config.Models,
		embeddings:          config.Embeddings,
		bindEmbedding:       config.BindEmbedding,
		client:              client,
		logger:              config.Logger,
	}, nil
}

func (h *Handler) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	if h.embeddingPath != "" && request.URL.Path == h.embeddingPath {
		h.serveEmbedding(writer, request)
		return
	}
	if h.modelInfoPath != "" && request.URL.Path == h.modelInfoPath {
		h.serveModelIdentity(writer, request)
		return
	}
	if h.isHealthRequest(request) {
		h.serveHealth(writer, request)
		return
	}
	if request.Method != http.MethodPost || request.URL.Path != h.path || request.URL.RawQuery != "" {
		http.NotFound(writer, request)
		return
	}
	if !authorized(request, h.token) {
		writeError(writer, http.StatusUnauthorized, "unauthorized")
		return
	}
	ctx, cancel := context.WithTimeout(request.Context(), requestTimeout)
	defer cancel()
	requestID := uuid.NewString()
	writer.Header().Set("X-Fusion-Request-ID", requestID)
	payload, ok := decodeRequest(writer, request, h.alias)
	if !ok {
		return
	}
	resolved, err := h.models.ResolvePlatformAgentModel(ctx)
	if err != nil || !usablePlatformModel(resolved) {
		h.logger.Warn("internal model bridge rejected platform model", "request_id", requestID)
		writeError(writer, http.StatusServiceUnavailable, "model unavailable")
		return
	}
	if expected := request.Header.Get("X-Fusion-Platform-Model"); expected != "" && expected != resolved.ModelID {
		writeError(writer, http.StatusConflict, "platform model changed")
		return
	}
	h.logger.Info("internal model bridge resolved platform model", "request_id", requestID, "gateway_id", resolved.GatewayID, "gateway_revision", resolved.GatewayRevision, "credential_revision", resolved.CredentialRevision, "logical_model", resolved.Model, "provider_id", resolved.ProviderID, "model_id", resolved.ModelID)
	upstream, err := upstreamRequest(ctx, resolved, payload)
	if err != nil {
		writeError(writer, http.StatusServiceUnavailable, "model unavailable")
		return
	}
	h.proxy(writer, upstream, requestID)
}

func (h *Handler) proxy(writer http.ResponseWriter, upstream *http.Request, requestID string) {
	response, err := h.client.Do(upstream)
	if err != nil {
		h.logger.Warn("internal model bridge upstream request failed", "request_id", requestID)
		writeError(writer, http.StatusBadGateway, "model unavailable")
		return
	}
	defer func() { _ = response.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(response.Body, maxResponse+1))
	if err != nil || len(data) > maxResponse {
		h.logger.Warn("internal model bridge upstream response unavailable", "request_id", requestID)
		writeError(writer, http.StatusBadGateway, "model unavailable")
		return
	}
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		logUpstreamRejected(h.logger, requestID, response.StatusCode, data)
		if response.StatusCode == http.StatusBadRequest || response.StatusCode == http.StatusUnprocessableEntity {
			writeError(writer, http.StatusBadRequest, "upstream rejected request")
			return
		}
		writeError(writer, http.StatusBadGateway, "model unavailable")
		return
	}
	if !validChatCompletion(data) {
		h.logger.Warn("internal model bridge upstream response was not a chat completion", "request_id", requestID)
		writeError(writer, http.StatusBadGateway, "model unavailable")
		return
	}
	writer.Header().Set("Content-Type", "application/json")
	writer.Header().Set("Content-Length", strconv.Itoa(len(data)))
	writer.WriteHeader(response.StatusCode)
	_, _ = writer.Write(data)
	h.logger.Info("internal model bridge completed", "request_id", requestID, "status", response.StatusCode)
}

func authorized(request *http.Request, expected string) bool {
	value := request.Header.Get("Authorization")
	if !strings.HasPrefix(value, "Bearer ") {
		return false
	}
	actual := strings.TrimSpace(strings.TrimPrefix(value, "Bearer "))
	return len(actual) == len(expected) && subtle.ConstantTimeCompare([]byte(actual), []byte(expected)) == 1
}

func supportsChatCompletions(model llmgateway.ResolvedModel) bool {
	supported := model.SupportedProtocols
	if len(supported) == 0 {
		supported = []runnerv1.ModelProtocol{model.Protocol}
	}
	return slices.Contains(supported, runnerv1.ModelProtocolOpenAIChatCompletions)
}

func decodeRequest(writer http.ResponseWriter, request *http.Request, alias string) (map[string]json.RawMessage, bool) {
	decoder := json.NewDecoder(http.MaxBytesReader(writer, request.Body, maxRequest))
	var payload map[string]json.RawMessage
	if err := decoder.Decode(&payload); err != nil || payload == nil || decoder.Decode(&struct{}{}) != io.EOF {
		writeError(writer, http.StatusBadRequest, "invalid request")
		return nil, false
	}
	if !supportedFields(payload) {
		writeError(writer, http.StatusBadRequest, "unsupported request field")
		return nil, false
	}
	if !jsonStringEquals(payload["model"], alias) {
		writeError(writer, http.StatusBadRequest, "invalid model")
		return nil, false
	}
	if raw, exists := payload["stream"]; exists && !jsonBoolEquals(raw, false) {
		writeError(writer, http.StatusBadRequest, "streaming is unsupported")
		return nil, false
	}
	if !validMessages(payload["messages"]) {
		writeError(writer, http.StatusBadRequest, "invalid request")
		return nil, false
	}
	payload["stream"] = json.RawMessage("false")
	return payload, true
}

func chatEndpoint(baseURL string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", errInvalidConfig
	}
	path := strings.TrimRight(parsed.Path, "/")
	if path == "" {
		path = "/v1"
	}
	parsed.Path = path + "/chat/completions"
	parsed.RawPath = ""
	return parsed.String(), nil
}

func jsonStringEquals(raw json.RawMessage, expected string) bool {
	var value string
	return json.Unmarshal(raw, &value) == nil && value == expected
}

func jsonBoolEquals(raw json.RawMessage, expected bool) bool {
	var value *bool
	return json.Unmarshal(raw, &value) == nil && value != nil && *value == expected
}

func validMessages(raw json.RawMessage) bool {
	var messages []json.RawMessage
	return json.Unmarshal(raw, &messages) == nil && len(messages) > 0
}

func validChatCompletion(data []byte) bool {
	var payload struct {
		Error   json.RawMessage `json:"error"`
		Choices []struct {
			Message map[string]json.RawMessage `json:"message"`
		} `json:"choices"`
	}
	if json.Unmarshal(data, &payload) != nil || len(payload.Error) > 0 && !bytes.Equal(bytes.TrimSpace(payload.Error), []byte("null")) || len(payload.Choices) == 0 {
		return false
	}
	for _, choice := range payload.Choices {
		if choice.Message != nil {
			return true
		}
	}
	return false
}

func writeError(writer http.ResponseWriter, status int, message string) {
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(status)
	_, _ = writer.Write([]byte(`{"error":{"message":"` + message + `"}}`))
}

func logUpstreamRejected(logger *slog.Logger, requestID string, status int, data []byte) {
	errType, errCode, errParam := extractSafeUpstreamError(data)
	attrs := make([]any, 0, 10)
	attrs = append(attrs, "request_id", requestID, "status", status)
	if errType != "" {
		attrs = append(attrs, "upstream_error_type", errType)
	}
	if errCode != "" {
		attrs = append(attrs, "upstream_error_code", errCode)
	}
	if errParam != "" {
		attrs = append(attrs, "upstream_error_param", errParam)
	}
	logger.Warn("internal model bridge upstream response rejected", attrs...)
}

func extractSafeUpstreamError(data []byte) (errType, errCode, errParam string) {
	var envelope struct {
		Error struct {
			Type  string `json:"type"`
			Code  string `json:"code"`
			Param string `json:"param"`
		} `json:"error"`
	}
	if json.Unmarshal(data, &envelope) != nil {
		return "", "", ""
	}
	return safeErrorIdentifier(envelope.Error.Type), safeErrorIdentifier(envelope.Error.Code), safeErrorIdentifier(envelope.Error.Param)
}

func safeErrorIdentifier(value string) string {
	trimmed := strings.TrimSpace(value)
	if !safeErrorIdentifierPattern.MatchString(trimmed) {
		return ""
	}
	return trimmed
}

func validPath(path string) bool {
	return strings.HasPrefix(path, "/") && !strings.ContainsAny(path, "?#")
}

func usablePlatformModel(model llmgateway.ResolvedModel) bool {
	return model.CredentialSource == llmgateway.CredentialSourcePlatform && strings.TrimSpace(model.ModelID) != "" && strings.TrimSpace(model.Secret) != "" && supportsChatCompletions(model)
}

// serveHealth 只验证桥本身和服务令牌，未配置平台模型时仍返回 ok。
func (h *Handler) serveHealth(writer http.ResponseWriter, request *http.Request) {
	if !authorized(request, h.token) {
		writeError(writer, http.StatusUnauthorized, "unauthorized")
		return
	}
	writer.Header().Set("Content-Type", "application/json")
	_, _ = writer.Write([]byte(`{"status":"ok"}`))
}

// upstreamRequest 根据最终 chat 协议生成地址，并只注入本次解析的真实模型和平台密钥。
// 例如 Anthropic 原始根地址 + chat 能力 → /v1/chat/completions，避免沿用 /messages 运行时地址。
func upstreamRequest(ctx context.Context, model llmgateway.ResolvedModel, payload map[string]json.RawMessage) (*http.Request, error) {
	base := model.RawBaseURL
	if base == "" {
		base = model.BaseURL
	}
	endpoint, err := chatEndpoint(llmgateway.RuntimeBaseURL(base, runnerv1.ModelProtocolOpenAIChatCompletions))
	if err != nil {
		return nil, err
	}
	payload["model"], _ = json.Marshal(model.ModelID)
	applyProviderChatCompat(endpoint, model.ModelID, payload)
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Authorization", "Bearer "+model.Secret)
	return request, nil
}

// applyProviderChatCompat 为百炼兼容接口的 Qwen 模型在非流式调用中显式关闭思考，防止返回 400。
func applyProviderChatCompat(endpoint, modelID string, payload map[string]json.RawMessage) {
	if isDashScopeEndpoint(endpoint) && isDashScopeQwenModel(modelID) {
		payload["enable_thinking"] = json.RawMessage("false")
	}
}

func isDashScopeEndpoint(endpoint string) bool {
	parsed, err := url.Parse(endpoint)
	if err != nil {
		return false
	}
	host := strings.ToLower(parsed.Hostname())
	return host == "dashscope.aliyuncs.com" ||
		host == "dashscope-intl.aliyuncs.com" ||
		strings.HasSuffix(host, ".dashscope.aliyuncs.com") ||
		strings.HasSuffix(host, ".maas.aliyuncs.com")
}

func isDashScopeQwenModel(modelID string) bool {
	base := strings.TrimSpace(modelID)
	if index := strings.LastIndex(base, "/"); index >= 0 {
		base = base[index+1:]
	}
	return strings.HasPrefix(strings.ToLower(base), "qwen")
}

func validConfig(config Config) bool {
	if config.Token == "" || config.Models == nil || !validPath(config.Path) || config.ModelAlias == "" {
		return false
	}
	if !validEmbeddingConfig(config) {
		return false
	}
	return validAuxiliaryPath(config.HealthPath, config.Path) && validAuxiliaryPath(config.ModelInfoPath, config.Path) && (config.ModelInfoPath == "" || config.ModelInfoPath != config.HealthPath)
}

func (h *Handler) isHealthRequest(request *http.Request) bool {
	return h.healthPath != "" && request.Method == http.MethodGet && request.URL.Path == h.healthPath && request.URL.RawQuery == ""
}

func supportedFields(payload map[string]json.RawMessage) bool {
	for field := range payload {
		switch field {
		case "model", "messages", "temperature", "top_p", "max_tokens", "max_completion_tokens", "response_format", "stream":
		default:
			return false
		}
	}
	return true
}

func validAuxiliaryPath(path, primary string) bool {
	return path == "" || validPath(path) && path != primary
}
func (h *Handler) serveModelIdentity(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet || r.URL.RawQuery != "" {
		http.NotFound(w, r)
		return
	}
	if !authorized(r, h.token) {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	model, err := h.models.ResolvePlatformAgentModel(ctx)
	if err != nil || !usablePlatformModel(model) {
		writeError(w, http.StatusServiceUnavailable, "model unavailable")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"model_id": model.ModelID})
}
