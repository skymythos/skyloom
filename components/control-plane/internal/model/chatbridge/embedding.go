package chatbridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	"github.com/google/uuid"
)

const (
	maxEmbeddingInputs     = 256
	maxEmbeddingDimensions = 16000
	// maxUpstreamEmbeddingBatch 限制单次发往上游向量服务的文本条数，兼容阿里云百炼等单批最多 10 行的服务端约束。
	maxUpstreamEmbeddingBatch = 10
)

// ErrEmbeddingConflict 表示当前平台 Embedding 模型身份或维度与历史向量空间冻结记录冲突。
var ErrEmbeddingConflict = errors.New("memory embedding binding conflict")

// PlatformEmbeddingResolver 只解析平台级当前 Embedding 连接，不接受工作区或个人凭据。
type PlatformEmbeddingResolver interface {
	ResolveCurrentPlatformEmbedding(context.Context) (llmgateway.ResolvedEmbedding, error)
}

// EmbeddingBinder 原子冻结全局记忆向量表对应的模型身份与维度，防止跨模型隐式混写。
type EmbeddingBinder func(ctx context.Context, modelID string, dimensions int) error

type embeddingWireRequest struct {
	Model          string          `json:"model"`
	Input          json.RawMessage `json:"input"`
	Dimensions     *int            `json:"dimensions,omitempty"`
	EncodingFormat string          `json:"encoding_format,omitempty"`
}

type embeddingVector struct {
	Object    string    `json:"object"`
	Index     int       `json:"index"`
	Embedding []float64 `json:"embedding"`
}

type embeddingUsage struct {
	PromptTokens int `json:"prompt_tokens"`
	TotalTokens  int `json:"total_tokens"`
}

type embeddingWireResponse struct {
	Object string            `json:"object"`
	Model  string            `json:"model"`
	Data   []embeddingVector `json:"data"`
	Usage  embeddingUsage    `json:"usage"`
}

func validEmbeddingConfig(config Config) bool {
	if config.EmbeddingPath == "" {
		return unsetEmbeddingConfig(config)
	}
	if !distinctEmbeddingPath(config) {
		return false
	}
	return config.EmbeddingAlias != "" && validEmbeddingDimensionBound(config.EmbeddingDimensions) && config.Embeddings != nil
}

func unsetEmbeddingConfig(config Config) bool {
	return config.EmbeddingAlias == "" && config.EmbeddingDimensions == 0 && config.Embeddings == nil && config.BindEmbedding == nil
}

func distinctEmbeddingPath(config Config) bool {
	return validAuxiliaryPath(config.EmbeddingPath, config.Path) && config.EmbeddingPath != config.HealthPath && config.EmbeddingPath != config.ModelInfoPath
}

func validEmbeddingDimensionBound(dimensions int) bool {
	return dimensions >= 1 && dimensions <= maxEmbeddingDimensions
}

func (h *Handler) serveEmbedding(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost || request.URL.RawQuery != "" {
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
	inputs, ok := h.decodeEmbeddingRequest(writer, request)
	if !ok {
		return
	}
	resolved, ok := h.resolveBoundEmbedding(ctx, writer, requestID)
	if !ok {
		return
	}
	h.proxyEmbeddingBatches(ctx, writer, resolved, inputs, requestID)
}

func (h *Handler) resolveBoundEmbedding(ctx context.Context, writer http.ResponseWriter, requestID string) (llmgateway.ResolvedEmbedding, bool) {
	resolved, err := h.embeddings.ResolveCurrentPlatformEmbedding(ctx)
	if err != nil || !usablePlatformEmbedding(resolved) {
		h.logger.Warn("internal model bridge rejected platform embedding", "request_id", requestID)
		writeError(writer, http.StatusServiceUnavailable, "embedding unavailable")
		return llmgateway.ResolvedEmbedding{}, false
	}
	if resolved.Dimension != h.embeddingDimensions {
		h.logger.Warn("internal model bridge embedding dimension mismatch", "request_id", requestID, "got", resolved.Dimension, "want", h.embeddingDimensions)
		writeError(writer, http.StatusConflict, "embedding dimension mismatch")
		return llmgateway.ResolvedEmbedding{}, false
	}
	if h.bindEmbedding != nil {
		if err = h.bindEmbedding(ctx, resolved.ModelID, resolved.Dimension); err != nil {
			if errors.Is(err, ErrEmbeddingConflict) {
				h.logger.Warn("internal model bridge rejected embedding drift", "request_id", requestID, "model_id", resolved.ModelID)
				writeError(writer, http.StatusConflict, "embedding model changed")
				return llmgateway.ResolvedEmbedding{}, false
			}
			writeError(writer, http.StatusServiceUnavailable, "embedding unavailable")
			return llmgateway.ResolvedEmbedding{}, false
		}
	}
	return resolved, true
}

func (h *Handler) decodeEmbeddingRequest(writer http.ResponseWriter, request *http.Request) ([]string, bool) {
	decoder := json.NewDecoder(http.MaxBytesReader(writer, request.Body, maxRequest))
	decoder.DisallowUnknownFields()
	var payload embeddingWireRequest
	if err := decoder.Decode(&payload); err != nil || decoder.Decode(&struct{}{}) != io.EOF {
		writeError(writer, http.StatusBadRequest, "invalid embedding request")
		return nil, false
	}
	if payload.Model != h.embeddingAlias {
		writeError(writer, http.StatusBadRequest, "invalid model")
		return nil, false
	}
	if payload.EncodingFormat != "" && payload.EncodingFormat != "float" {
		writeError(writer, http.StatusBadRequest, "unsupported encoding format")
		return nil, false
	}
	if payload.Dimensions != nil && *payload.Dimensions != h.embeddingDimensions {
		writeError(writer, http.StatusBadRequest, "invalid embedding dimensions")
		return nil, false
	}
	inputs, ok := parseEmbeddingInputs(payload.Input)
	if !ok {
		writeError(writer, http.StatusBadRequest, "invalid embedding input")
		return nil, false
	}
	return inputs, true
}

func parseEmbeddingInputs(raw json.RawMessage) ([]string, bool) {
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, false
	}
	var single string
	if json.Unmarshal(raw, &single) == nil {
		return []string{single}, true
	}
	var batch []string
	if json.Unmarshal(raw, &batch) != nil || len(batch) == 0 || len(batch) > maxEmbeddingInputs {
		return nil, false
	}
	return batch, true
}

func usablePlatformEmbedding(model llmgateway.ResolvedEmbedding) bool {
	if model.CredentialSource != llmgateway.CredentialSourcePlatform || strings.TrimSpace(model.ModelID) == "" || model.Dimension <= 0 {
		return false
	}
	hasHeader := model.AuthHeaderKey != "" && model.AuthHeaderValue != ""
	hasBearer := model.AuthHeaderKey == "" && model.AuthHeaderValue == "" && strings.TrimSpace(model.Secret) != ""
	return hasHeader || hasBearer
}

// upstreamEmbeddingRequest 仅向上游转发真实 ModelID、文本数组与 float 编码，不透传 OpenAI 专有的 dimensions，
// 从而兼容 BAAI/bge-m3、llama.cpp 等非 Matryoshka 服务，并在响应阶段严格核验向量长度。
func upstreamEmbeddingRequest(ctx context.Context, model llmgateway.ResolvedEmbedding, inputs []string) (*http.Request, error) {
	base := model.RawBaseURL
	if base == "" {
		base = model.BaseURL
	}
	chatURL, err := chatEndpoint(base)
	if err != nil {
		return nil, err
	}
	endpoint := strings.TrimSuffix(chatURL, "/chat/completions") + "/embeddings"
	body, err := json.Marshal(map[string]any{"model": model.ModelID, "input": inputs, "encoding_format": "float"})
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	if model.AuthHeaderKey != "" && model.AuthHeaderValue != "" {
		request.Header.Set(model.AuthHeaderKey, model.AuthHeaderValue)
	} else {
		request.Header.Set("Authorization", "Bearer "+model.Secret)
	}
	return request, nil
}

func (h *Handler) proxyEmbeddingBatches(ctx context.Context, writer http.ResponseWriter, resolved llmgateway.ResolvedEmbedding, inputs []string, requestID string) {
	allVectors := make([]embeddingVector, 0, len(inputs))
	var totalUsage embeddingUsage
	for offset := 0; offset < len(inputs); offset += maxUpstreamEmbeddingBatch {
		end := min(offset+maxUpstreamEmbeddingBatch, len(inputs))
		upstream, err := upstreamEmbeddingRequest(ctx, resolved, inputs[offset:end])
		if err != nil {
			writeError(writer, http.StatusServiceUnavailable, "embedding unavailable")
			return
		}
		vectors, usage, ok := h.fetchEmbeddingBatch(writer, upstream, end-offset, requestID)
		if !ok {
			return
		}
		for index, item := range vectors {
			item.Index = offset + index
			allVectors = append(allVectors, item)
		}
		totalUsage.PromptTokens += usage.PromptTokens
		totalUsage.TotalTokens += usage.TotalTokens
	}
	encoded, err := json.Marshal(embeddingWireResponse{Object: "list", Model: h.embeddingAlias, Data: allVectors, Usage: totalUsage})
	if err != nil {
		writeError(writer, http.StatusBadGateway, "embedding unavailable")
		return
	}
	writer.Header().Set("Content-Type", "application/json")
	writer.Header().Set("Cache-Control", "no-store")
	writer.Header().Set("Content-Length", strconv.Itoa(len(encoded)))
	writer.WriteHeader(http.StatusOK)
	_, _ = writer.Write(encoded)
}

func (h *Handler) fetchEmbeddingBatch(writer http.ResponseWriter, upstream *http.Request, count int, requestID string) ([]embeddingVector, embeddingUsage, bool) {
	response, err := h.client.Do(upstream)
	if err != nil {
		h.logger.Warn("internal model bridge embedding upstream failed", "request_id", requestID)
		writeError(writer, http.StatusBadGateway, "embedding unavailable")
		return nil, embeddingUsage{}, false
	}
	defer func() { _ = response.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(response.Body, maxResponse+1))
	if err != nil || len(data) > maxResponse || response.StatusCode != http.StatusOK {
		h.logger.Warn("internal model bridge embedding response rejected", "request_id", requestID, "status", response.StatusCode)
		writeError(writer, http.StatusBadGateway, "embedding unavailable")
		return nil, embeddingUsage{}, false
	}
	vectors, usage, ok := parseEmbeddingBatch(data, count, h.embeddingDimensions)
	if !ok {
		h.logger.Warn("internal model bridge invalid embedding payload", "request_id", requestID)
		writeError(writer, http.StatusBadGateway, "embedding unavailable")
		return nil, embeddingUsage{}, false
	}
	return vectors, usage, true
}

func parseEmbeddingBatch(data []byte, count, dimensions int) ([]embeddingVector, embeddingUsage, bool) {
	var raw struct {
		Error json.RawMessage   `json:"error"`
		Data  []embeddingVector `json:"data"`
		Usage embeddingUsage    `json:"usage"`
	}
	if json.Unmarshal(data, &raw) != nil || len(raw.Error) > 0 && !bytes.Equal(bytes.TrimSpace(raw.Error), []byte("null")) || len(raw.Data) != count {
		return nil, embeddingUsage{}, false
	}
	seen := make([]bool, count)
	vectors := make([]embeddingVector, count)
	for _, item := range raw.Data {
		if item.Index < 0 || item.Index >= count || seen[item.Index] || len(item.Embedding) != dimensions {
			return nil, embeddingUsage{}, false
		}
		seen[item.Index] = true
		vectors[item.Index] = embeddingVector{Object: "embedding", Index: item.Index, Embedding: item.Embedding}
	}
	return vectors, raw.Usage, true
}
