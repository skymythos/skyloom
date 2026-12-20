package eino

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"github.com/cloudwego/eino-ext/components/model/claude"
	einoopenai "github.com/cloudwego/eino-ext/components/model/openai"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	jsonschema "github.com/eino-contrib/jsonschema"
)

type chatSession struct {
	model     model.ChatModel
	messages  []*schema.Message
	options   []model.Option
	guard     *singleAttemptTransport
	stream    bool
	anthropic bool
	// Eino's Claude adapter represents an empty tool input object as "".
	// Keep that protocol-specific representation out of the governed tool loop.
	emptyToolArgumentsAsObject bool
}

// singleAttemptTransport cancels only the current Generate context after its
// first failed HTTP exchange. Provider SDKs therefore cannot turn one governed
// model call into hidden network retries, while a later tool-loop model call
// receives a fresh child context and remains available.
type singleAttemptTransport struct {
	base        http.RoundTripper
	mu          sync.Mutex
	cancel      context.CancelFunc
	traceID     string
	statusCode  int
	exchangeErr error
}

func (t *singleAttemptTransport) begin(ctx context.Context) (context.Context, context.CancelFunc) {
	callCtx, cancel := context.WithCancel(ctx)
	t.mu.Lock()
	t.cancel = cancel
	t.traceID = ""
	t.statusCode = 0
	t.exchangeErr = nil
	t.mu.Unlock()
	return callCtx, func() {
		cancel()
		t.mu.Lock()
		t.cancel = nil
		t.mu.Unlock()
	}
}

func (t *singleAttemptTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	response, err := t.base.RoundTrip(request)
	if response != nil {
		t.mu.Lock()
		t.traceID = response.Header.Get("X-Trace-Id")
		t.statusCode = response.StatusCode
		t.mu.Unlock()
	}
	if err != nil || (response != nil && response.StatusCode >= http.StatusBadRequest) {
		t.mu.Lock()
		if err != nil {
			t.exchangeErr = err
		}
		cancel := t.cancel
		t.mu.Unlock()
		if cancel != nil {
			cancel()
		}
	}
	return response, err
}

const nonStreamingMaxTimeout = 30 * time.Second

func shouldUseStreamingForBudget(timeout time.Duration) bool {
	return timeout == 0 || timeout > nonStreamingMaxTimeout
}

func toolCallOutcomePhase(output json.RawMessage) agentruntime.RuntimeCallPhase {
	var parsed struct {
		IsError bool `json:"isError"`
	}
	if json.Unmarshal(output, &parsed) == nil && parsed.IsError {
		return agentruntime.RuntimeCallFailed
	}
	return agentruntime.RuntimeCallCompleted
}

func guardedHTTPClient(timeout time.Duration) (*http.Client, *singleAttemptTransport) {
	guard := &singleAttemptTransport{base: http.DefaultTransport}
	if timeout <= 0 {
		return safehttp.NewStreamingWithTransport(guard), guard
	}
	return safehttp.NewWithTransport(guard, timeout, false), guard
}

// runtimeContext keeps the caller's cancellation chain while making an absent
// RuntimeBudget deadline explicit. context.WithTimeout(ctx, 0) would cancel
// immediately, which is not the zero-budget contract.
func runtimeContext(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if timeout == 0 {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, timeout)
}

func newProviderSession(ctx context.Context, request agentruntime.RuntimeRequest, tools []agentruntime.RuntimeTool) (providerSession, error) {
	switch request.Protocol {
	case modelconfig.ModelProtocolOpenAIResponses:
		return newResponsesSession(ctx, request, tools)
	case modelconfig.ModelProtocolOpenAIChatCompletions:
		return newOpenAIChatSession(ctx, request, tools)
	case modelconfig.ModelProtocolAnthropicMessages:
		return newAnthropicSession(ctx, request, tools)
	default:
		return nil, ErrInvalidRequest
	}
}

func newOpenAIChatSession(ctx context.Context, request agentruntime.RuntimeRequest, tools []agentruntime.RuntimeTool) (providerSession, error) {
	responseFormat, err := openAIChatStructuredOutput(request.StructuredOutput)
	if err != nil {
		return nil, err
	}
	httpClient, guard := guardedHTTPClient(request.Budget.Timeout)
	extraFields := map[string]any(nil)
	if len(tools) > 0 {
		extraFields = map[string]any{"parallel_tool_calls": false}
	}
	chatModel, err := einoopenai.NewChatModel(ctx, &einoopenai.ChatModelConfig{
		APIKey: request.APIKey, BaseURL: openAIResponsesBaseURL(request.BaseURL), Model: request.Model,
		HTTPClient: httpClient, ResponseFormat: responseFormat, ExtraFields: extraFields, MaxCompletionTokens: outputTokenLimit(request),
	})
	if err != nil {
		return nil, err
	}
	_, options, err := queryToolOptions(tools)
	if err != nil {
		return nil, ErrInvalidRequest
	}
	useStream := shouldUseStreamingForBudget(request.Budget.Timeout)
	return &chatSession{model: chatModel, messages: chatMessages(request), options: options, guard: guard, stream: useStream}, nil
}

func newAnthropicSession(ctx context.Context, request agentruntime.RuntimeRequest, tools []agentruntime.RuntimeTool) (providerSession, error) {
	responseFormat, err := anthropicStructuredOutput(request.StructuredOutput)
	if err != nil {
		return nil, err
	}
	baseURL := anthropicBaseURL(request.BaseURL)
	disableParallel := true
	httpClient, guard := guardedHTTPClient(request.Budget.Timeout)
	maxTokens := request.MaxOutputTokens
	if limit := outputTokenLimit(request); limit != nil && (maxTokens == 0 || *limit < maxTokens) {
		maxTokens = *limit
	}
	chatModel, err := claude.NewChatModel(ctx, &claude.Config{
		APIKey: request.APIKey, BaseURL: &baseURL, Model: request.Model, MaxTokens: maxTokens,
		HTTPClient: httpClient, RequestTimeout: request.Budget.Timeout, DisableParallelToolUse: &disableParallel,
		ResponseFormat: responseFormat,
	})
	if err != nil {
		return nil, err
	}
	_, options, err := queryToolOptions(tools)
	if err != nil {
		return nil, ErrInvalidRequest
	}
	// Anthropic's non-streaming SDK path enforces a provider-selected request
	// timeout and long non-streaming responses risk intermediate proxy idle
	// cutoffs. Use streaming when there is no deadline or the budget exceeds
	// the short non-streaming window so the platform deadline owns the lifetime.
	useStream := shouldUseStreamingForBudget(request.Budget.Timeout)
	return &chatSession{model: chatModel, messages: chatMessages(request), options: options, guard: guard, stream: useStream, anthropic: true, emptyToolArgumentsAsObject: true}, nil
}

func outputTokenLimit(request agentruntime.RuntimeRequest) *int {
	if request.OutputTokenLimit <= 0 {
		return nil
	}
	limit := request.OutputTokenLimit
	if request.MaxOutputTokens > 0 && request.MaxOutputTokens < limit {
		limit = request.MaxOutputTokens
	}
	return &limit
}

func (s *chatSession) Generate(ctx context.Context, onDelta func(context.Context, string) error) (out providerOutput, err error) {
	defer func() {
		s.guard.mu.Lock()
		out.traceID, out.statusCode, out.transportErr = s.guard.traceID, s.guard.statusCode, s.guard.exchangeErr
		s.guard.mu.Unlock()
	}()
	callCtx, finish := s.guard.begin(ctx)
	defer finish()
	var message *schema.Message
	if s.stream || onDelta != nil {
		message, err = streamChatMessage(callCtx, s.model, s.messages, s.options, onDelta)
	} else {
		message, err = s.model.Generate(callCtx, s.messages, s.options...)
	}
	if err != nil {
		return providerOutput{}, err
	}
	if message == nil {
		return providerOutput{}, ErrEmptyModelResponse
	}
	s.messages = append(s.messages, message)
	out = providerOutput{text: message.Content, reasoning: message.ReasoningContent}
	if chatReachedOutputTokenLimit(message) {
		return out, ErrOutputTokenLimit
	}
	if message.ResponseMeta != nil && message.ResponseMeta.Usage != nil {
		usage := message.ResponseMeta.Usage
		out.inputTokens, out.outputTokens, out.totalTokens = usage.PromptTokens, usage.CompletionTokens, usage.TotalTokens
		out.cacheReadTokens = usage.PromptTokenDetails.CachedTokens
		out.reasoningTokens = usage.CompletionTokensDetails.ReasoningTokens
	}
	if s.anthropic {
		out.cacheWriteTokens, _ = claude.GetCacheCreationInputTokens(message)
	}
	for index, call := range message.ToolCalls {
		if s.emptyToolArgumentsAsObject && call.Function.Arguments == "" {
			call.Function.Arguments = "{}"
			message.ToolCalls[index] = call
		}
		out.calls = append(out.calls, providerToolCall{id: call.ID, name: call.Function.Name, arguments: call.Function.Arguments})
	}
	if out.text == "" && len(out.calls) == 0 {
		return out, ErrEmptyModelResponse
	}
	return out, nil
}

func streamChatMessage(ctx context.Context, chatModel model.ChatModel, messages []*schema.Message, options []model.Option, onDelta func(context.Context, string) error) (*schema.Message, error) {
	stream, err := chatModel.Stream(ctx, messages, options...)
	if err != nil {
		return nil, err
	}
	defer stream.Close()
	var chunks []*schema.Message
	for {
		chunk, receiveErr := stream.Recv()
		if errors.Is(receiveErr, io.EOF) {
			break
		}
		if receiveErr != nil {
			return nil, receiveErr
		}
		if chunk != nil {
			if onDelta != nil && chunk.Content != "" {
				if err := onDelta(ctx, chunk.Content); err != nil {
					return nil, err
				}
			}
			chunks = append(chunks, chunk)
		}
	}
	if len(chunks) == 0 {
		return nil, ErrEmptyModelResponse
	}
	message, err := schema.ConcatMessages(chunks)
	if err != nil {
		return nil, err
	}
	if message == nil || message.ResponseMeta == nil || strings.TrimSpace(message.ResponseMeta.FinishReason) == "" {
		return nil, ErrEmptyModelResponse
	}
	return message, nil
}

func chatReachedOutputTokenLimit(message *schema.Message) bool {
	if message == nil || message.ResponseMeta == nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(message.ResponseMeta.FinishReason)) {
	case "length", "max_tokens":
		return true
	default:
		return false
	}
}

func (s *chatSession) AppendToolResults(results []providerToolResult) {
	for _, result := range results {
		s.messages = append(s.messages, schema.ToolMessage(string(result.output), result.call.id, schema.WithToolName(result.call.name)))
	}
}

func chatMessages(request agentruntime.RuntimeRequest) []*schema.Message {
	result := make([]*schema.Message, 0, 4+len(request.History))
	if system := strings.TrimSpace(request.SystemPrompt); system != "" {
		result = append(result, schema.SystemMessage(system))
	}
	if personal := strings.TrimSpace(request.PersonalContext); personal != "" {
		result = append(result, schema.SystemMessage("PersonalContext:\n"+personal))
	}
	if trusted := strings.TrimSpace(request.TrustedContext); trusted != "" {
		result = append(result, schema.SystemMessage(trustedRuntimePrompt+trusted))
	}
	for _, item := range request.History {
		if item.Role == "assistant" {
			result = append(result, schema.AssistantMessage(item.Text, nil))
		} else {
			result = append(result, schema.UserMessage(item.Text))
		}
	}
	return append(result, schema.UserMessage(request.UserMessage))
}

func parseStructuredSchema(output *agentruntime.StructuredOutput) (*jsonschema.Schema, error) {
	if output == nil {
		return nil, nil
	}
	if _, err := structuredTextConfig(output); err != nil {
		return nil, ErrInvalidRequest
	}
	var parsed jsonschema.Schema
	if json.Unmarshal(output.Schema, &parsed) != nil {
		return nil, ErrInvalidRequest
	}
	return &parsed, nil
}

func openAIChatStructuredOutput(output *agentruntime.StructuredOutput) (*einoopenai.ChatCompletionResponseFormat, error) {
	schemaValue, err := parseStructuredSchema(output)
	if err != nil || output == nil {
		return nil, err
	}
	return &einoopenai.ChatCompletionResponseFormat{Type: einoopenai.ChatCompletionResponseFormatTypeJSONSchema, JSONSchema: &einoopenai.ChatCompletionResponseFormatJSONSchema{Name: strings.TrimSpace(output.Name), Description: strings.TrimSpace(output.Description), Strict: output.Strict, JSONSchema: schemaValue}}, nil
}

func anthropicStructuredOutput(output *agentruntime.StructuredOutput) (*claude.ResponseFormat, error) {
	schemaValue, err := parseStructuredSchema(output)
	if err != nil || output == nil {
		return nil, err
	}
	return &claude.ResponseFormat{Schema: schemaValue}, nil
}

func anthropicBaseURL(raw string) string {
	parsed, _ := url.Parse(strings.TrimSpace(raw))
	path := strings.TrimRight(parsed.Path, "/")
	if path == "/v1" {
		path = ""
	} else if strings.HasSuffix(path, "/v1") {
		path = strings.TrimSuffix(path, "/v1")
	}
	parsed.Path = path
	return parsed.String()
}
