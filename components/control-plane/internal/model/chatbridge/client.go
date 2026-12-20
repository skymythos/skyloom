package chatbridge

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"github.com/google/uuid"
)

var (
	// ErrModelUnavailable 表示平台默认模型尚未配置或当前上游调用不可用。
	ErrModelUnavailable = errors.New("platform model unavailable")
	// ErrUpstreamRejected 表示上游模型服务拒绝了本次请求参数。
	ErrUpstreamRejected = errors.New("platform model upstream rejected request")
)

// ChatMessage 表示直接调用平台默认模型时的单条对话消息。
type ChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// CompletionRequest 描述进程内调用平台默认模型的一次非流式聊天补全请求。
type CompletionRequest struct {
	Messages       []ChatMessage
	Temperature    *float64
	MaxTokens      *int
	ResponseFormat map[string]any
	Timeout        time.Duration
}

// CompletionResult 返回平台模型生成的文本内容与实际解析到的模型标识。
type CompletionResult struct {
	Content string
	ModelID string
}

// PlatformChatClient 为控制面原生模块提供不经 HTTP 回环的进程内平台默认模型调用客户端。
type PlatformChatClient struct {
	models PlatformModelResolver
	client *http.Client
	logger *slog.Logger
}

// NewPlatformChatClient 基于平台模型解析器创建进程内聊天客户端。
func NewPlatformChatClient(models PlatformModelResolver, httpClient *http.Client, logger *slog.Logger) (*PlatformChatClient, error) {
	if models == nil {
		return nil, errInvalidConfig
	}
	client := cloneHTTPClient(httpClient)
	if logger == nil {
		logger = slog.Default()
	}
	return &PlatformChatClient{
		models: models,
		client: client,
		logger: logger,
	}, nil
}

// Available 检查当前平台默认对话模型与凭据是否就绪。
func (c *PlatformChatClient) Available(ctx context.Context) bool {
	if c == nil || c.models == nil {
		return false
	}
	checkCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	resolved, err := c.models.ResolvePlatformAgentModel(checkCtx)
	return err == nil && usablePlatformModel(resolved)
}

// Complete 使用平台当前默认模型执行一次非流式聊天补全。
func (c *PlatformChatClient) Complete(ctx context.Context, req CompletionRequest) (CompletionResult, error) {
	if c == nil || c.models == nil || len(req.Messages) == 0 {
		return CompletionResult{}, ErrModelUnavailable
	}
	timeout := clampRequestTimeout(req.Timeout)
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	resolved, err := c.models.ResolvePlatformAgentModel(callCtx)
	if err != nil || !usablePlatformModel(resolved) {
		return CompletionResult{}, ErrModelUnavailable
	}
	upstream, err := c.buildUpstreamRequest(callCtx, resolved, req)
	if err != nil {
		return CompletionResult{}, err
	}
	data, err := c.executeUpstream(upstream, uuid.NewString())
	if err != nil {
		return CompletionResult{}, err
	}
	content, err := extractCompletionText(data)
	if err != nil {
		return CompletionResult{}, err
	}
	return CompletionResult{Content: content, ModelID: resolved.ModelID}, nil
}

func clampRequestTimeout(t time.Duration) time.Duration {
	if t <= 0 || t > requestTimeout {
		return requestTimeout
	}
	return t
}

func (c *PlatformChatClient) buildUpstreamRequest(
	ctx context.Context,
	resolved llmgateway.ResolvedModel,
	req CompletionRequest,
) (*http.Request, error) {
	payload, err := buildCompletionPayload(resolved.ModelID, req)
	if err != nil {
		return nil, err
	}
	upstream, err := upstreamRequest(ctx, resolved, payload)
	if err != nil {
		return nil, ErrModelUnavailable
	}
	return upstream, nil
}

func cloneHTTPClient(httpClient *http.Client) *http.Client {
	return safehttp.CloneWithTimeout(httpClient, requestTimeout, true)
}

func buildCompletionPayload(modelID string, req CompletionRequest) (map[string]json.RawMessage, error) {
	rawMsgs, err := json.Marshal(req.Messages)
	if err != nil {
		return nil, err
	}
	payload := map[string]json.RawMessage{
		"messages": rawMsgs,
		"stream":   json.RawMessage("false"),
	}
	applyModelTokenCompat(modelID, req, payload)
	if len(req.ResponseFormat) > 0 {
		rawFmt, err := json.Marshal(req.ResponseFormat)
		if err != nil {
			return nil, err
		}
		payload["response_format"] = rawFmt
	}
	return payload, nil
}

func applyModelTokenCompat(modelID string, req CompletionRequest, payload map[string]json.RawMessage) {
	reasoningLike := isReasoningOrGPT5Plus(modelID)
	if req.Temperature != nil && !reasoningLike {
		if raw, err := json.Marshal(*req.Temperature); err == nil {
			payload["temperature"] = raw
		}
	}
	if req.MaxTokens == nil || *req.MaxTokens <= 0 {
		return
	}
	raw, err := json.Marshal(*req.MaxTokens)
	if err != nil {
		return
	}
	if reasoningLike {
		payload["max_completion_tokens"] = raw
		return
	}
	payload["max_tokens"] = raw
}

func isReasoningOrGPT5Plus(modelID string) bool {
	base := strings.ToLower(strings.TrimSpace(modelID))
	if idx := strings.LastIndex(base, "/"); idx >= 0 {
		base = base[idx+1:]
	}
	for _, prefix := range []string{"gpt-5", "gpt-6", "o1", "o3", "o4"} {
		if strings.HasPrefix(base, prefix) {
			return true
		}
	}
	return false
}

func (c *PlatformChatClient) executeUpstream(upstream *http.Request, requestID string) ([]byte, error) {
	resp, err := c.client.Do(upstream)
	if err != nil {
		c.logger.Warn("platform chat client upstream failed", "request_id", requestID)
		return nil, ErrModelUnavailable
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil || len(data) > maxResponse {
		return nil, ErrModelUnavailable
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		logUpstreamRejected(c.logger, requestID, resp.StatusCode, data)
		if resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnprocessableEntity {
			return nil, ErrUpstreamRejected
		}
		return nil, ErrModelUnavailable
	}
	if !validChatCompletion(data) {
		return nil, ErrModelUnavailable
	}
	return data, nil
}

func extractCompletionText(data []byte) (string, error) {
	var parsed struct {
		Choices []struct {
			Message struct {
				Content any `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if json.Unmarshal(data, &parsed) != nil || len(parsed.Choices) == 0 {
		return "", ErrModelUnavailable
	}
	switch v := parsed.Choices[0].Message.Content.(type) {
	case string:
		return v, nil
	default:
		raw, err := json.Marshal(v)
		if err != nil {
			return "", ErrModelUnavailable
		}
		return string(raw), nil
	}
}
