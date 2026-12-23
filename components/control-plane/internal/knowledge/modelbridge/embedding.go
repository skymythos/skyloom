package modelbridge

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	"github.com/google/uuid"
)

const EmbeddingPath = "/internal/lightrag/v1/embeddings"

// maxUpstreamEmbeddingBatch 限制单次发往上游向量服务的文本条数，兼容阿里云百炼等单批最多 10 行的服务端约束。
const maxUpstreamEmbeddingBatch = 10

type EmbeddingModelResolver interface {
	ResolveKnowledgeEmbedding(context.Context, string) (llmgateway.ResolvedEmbedding, error)
}

type embeddingRequest struct {
	Model string   `json:"model"`
	Input []string `json:"input"`
}

type embeddingVector struct {
	Index     int       `json:"index"`
	Embedding []float64 `json:"embedding"`
}

type embeddingResponse struct {
	Model string            `json:"model"`
	Data  []embeddingVector `json:"data"`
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
	input, baseID, err := decodeEmbedding(writer, request)
	if err != nil {
		writeError(writer, http.StatusBadRequest, "invalid embedding request")
		return
	}
	if h.embeddings == nil {
		writeError(writer, http.StatusServiceUnavailable, "embedding unavailable")
		return
	}
	resolved, err := h.embeddings.ResolveKnowledgeEmbedding(request.Context(), baseID)
	if err != nil || !embeddingCredentialSourceValid(resolved.CredentialSource) || resolved.CredentialRevision == 0 {
		writeError(writer, http.StatusServiceUnavailable, "embedding authorization unavailable")
		return
	}
	output, err := h.requestEmbedding(request.Context(), resolved, input)
	if err != nil {
		writeError(writer, http.StatusBadGateway, "embedding request failed")
		return
	}
	output.Model = input.Model
	writer.Header().Set("Content-Type", "application/json")
	writer.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(writer).Encode(output)
}

func embeddingCredentialSourceValid(source llmgateway.CredentialSource) bool {
	return source == llmgateway.CredentialSourceWorkspace || source == llmgateway.CredentialSourcePlatform
}

func decodeEmbedding(writer http.ResponseWriter, request *http.Request) (embeddingRequest, string, error) {
	var input embeddingRequest
	decoder := json.NewDecoder(http.MaxBytesReader(writer, request.Body, maxRequest))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		return input, "", err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return input, "", errInvalidConfig
	}
	if !strings.HasPrefix(input.Model, "fusion-kb:kb_") || len(input.Input) == 0 || len(input.Input) > 256 {
		return input, "", errInvalidConfig
	}
	id, err := uuid.Parse(strings.TrimPrefix(input.Model, "fusion-kb:kb_"))
	return input, id.String(), err
}

func (h *Handler) requestEmbedding(ctx context.Context, model llmgateway.ResolvedEmbedding, input embeddingRequest) (embeddingResponse, error) {
	endpoint, headerKey, headerValue, err := embeddingTarget(model)
	if err != nil {
		return embeddingResponse{}, err
	}
	vectors := make([]embeddingVector, 0, len(input.Input))
	for offset := 0; offset < len(input.Input); offset += maxUpstreamEmbeddingBatch {
		end := min(offset+maxUpstreamEmbeddingBatch, len(input.Input))
		batch, err := h.requestEmbeddingBatch(ctx, endpoint, headerKey, headerValue, model.ModelID, model.Dimension, input.Input[offset:end])
		if err != nil {
			return embeddingResponse{}, err
		}
		for index, item := range batch {
			item.Index = offset + index
			vectors = append(vectors, item)
		}
	}
	return embeddingResponse{Data: vectors}, nil
}

func embeddingTarget(model llmgateway.ResolvedEmbedding) (endpoint, headerKey, headerValue string, err error) {
	endpoint, err = chatEndpoint(model.BaseURL)
	if err != nil || model.Dimension <= 0 {
		return "", "", "", errInvalidConfig
	}
	endpoint = strings.TrimSuffix(endpoint, "/chat/completions") + "/embeddings"
	if model.AuthHeaderKey != "" && model.AuthHeaderValue != "" {
		return endpoint, model.AuthHeaderKey, model.AuthHeaderValue, nil
	}
	if model.AuthHeaderKey == "" && model.AuthHeaderValue == "" && model.Secret != "" {
		return endpoint, "Authorization", "Bearer " + model.Secret, nil
	}
	return "", "", "", errInvalidConfig
}

func (h *Handler) requestEmbeddingBatch(ctx context.Context, endpoint, headerKey, headerValue, modelID string, dimension int, batch []string) ([]embeddingVector, error) {
	body, err := json.Marshal(map[string]any{"model": modelID, "input": batch, "encoding_format": "float"})
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	request.Header.Set(headerKey, headerValue)
	request.Header.Set("Content-Type", "application/json")
	response, err := h.client.Do(request)
	if err != nil {
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	var output embeddingResponse
	decoder := json.NewDecoder(io.LimitReader(response.Body, maxResponse+1))
	if response.StatusCode != http.StatusOK || decoder.Decode(&output) != nil {
		return nil, errInvalidConfig
	}
	return orderValidEmbeddings(output.Data, len(batch), dimension)
}

func orderValidEmbeddings(vectors []embeddingVector, count, dimension int) ([]embeddingVector, error) {
	if len(vectors) != count {
		return nil, errInvalidConfig
	}
	seen := make([]bool, count)
	ordered := make([]embeddingVector, count)
	for _, vector := range vectors {
		if vector.Index < 0 || vector.Index >= count || seen[vector.Index] || len(vector.Embedding) != dimension {
			return nil, errInvalidConfig
		}
		seen[vector.Index] = true
		ordered[vector.Index] = vector
	}
	return ordered, nil
}
