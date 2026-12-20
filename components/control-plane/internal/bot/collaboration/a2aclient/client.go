// Package a2aclient implements the governed outbound A2A v1.0 client used by
// confirmed Role Agent Sessions.
package a2aclient

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

const maxResponseBytes = 2 << 20

type Credential struct {
	Authorization string
	Headers       map[string]string
}

type CredentialResolver interface {
	ResolveAgentCredential(context.Context, identity.Principal, collaboration.AgentLock) (Credential, error)
}

type AnonymousCredentialResolver struct{}

func (AnonymousCredentialResolver) ResolveAgentCredential(_ context.Context, _ identity.Principal, lock collaboration.AgentLock) (Credential, error) {
	if len(lock.SecurityRequirements) > 0 {
		return Credential{}, collaboration.ErrForbidden
	}
	return Credential{}, nil
}

type ManagedCredentialService interface {
	ResolveCredential(context.Context, identity.Principal, collaboration.AgentLock) (collaboration.ResolvedCredential, error)
}

type ManagedCredentialResolver struct{ Service ManagedCredentialService }

func (r ManagedCredentialResolver) ResolveAgentCredential(ctx context.Context, principal identity.Principal, lock collaboration.AgentLock) (Credential, error) {
	if r.Service == nil {
		return Credential{}, collaboration.ErrForbidden
	}
	value, err := r.Service.ResolveCredential(ctx, principal, lock)
	if err != nil {
		return Credential{}, err
	}
	return Credential{Authorization: value.Authorization, Headers: value.Headers}, nil
}

type Client struct {
	http        *http.Client
	credentials CredentialResolver
}

func New(httpClient *http.Client, credentials CredentialResolver) (*Client, error) {
	if credentials == nil {
		return nil, collaboration.ErrInvalid
	}
	if httpClient == nil {
		httpClient = safehttp.NewWithHeaderTimeout(90*time.Second, 90*time.Second, true)
	} else {
		httpClient = safehttp.CloneWithTimeout(httpClient, 2*time.Minute, true)
	}
	return &Client{http: httpClient, credentials: credentials}, nil
}

func (client *Client) Invoke(ctx context.Context, principal identity.Principal, lock collaboration.AgentLock, input collaboration.InvokeInput) (collaboration.InvokeOutput, error) {
	var credential Credential
	if len(input.Configuration) > 0 {
		config, err := collaboration.ParseRuntimeConfiguration(input.Configuration)
		if err != nil {
			return collaboration.InvokeOutput{}, collaboration.ErrInvalid
		}
		credential = Credential{Authorization: config.Authorization, Headers: config.Headers}
		if len(lock.SecurityRequirements) > 0 && credential.Authorization == "" && len(credential.Headers) == 0 {
			return collaboration.InvokeOutput{}, collaboration.ErrForbidden
		}
	} else {
		var err error
		credential, err = client.credentials.ResolveAgentCredential(ctx, principal, lock)
		if err != nil {
			return collaboration.InvokeOutput{}, collaboration.ErrForbidden
		}
	}
	if !validCredential(credential) {
		return collaboration.InvokeOutput{}, collaboration.ErrForbidden
	}
	binding := strings.ToUpper(strings.TrimSpace(lock.ProtocolBinding))
	switch binding {
	case "JSONRPC":
		return client.invokeJSONRPC(ctx, lock, input, credential)
	case "HTTP+JSON":
		return client.invokeHTTPJSON(ctx, lock, input, credential)
	default:
		return collaboration.InvokeOutput{}, collaboration.ErrUnsupportedBinding
	}
}

type a2aJSONRPCRequest struct {
	JSONRPC string                `json:"jsonrpc"`
	ID      string                `json:"id"`
	Method  string                `json:"method"`
	Params  a2aSendMessageRequest `json:"params"`
}

type a2aSendMessageRequest struct {
	Message       a2aMessage       `json:"message"`
	Configuration a2aConfiguration `json:"configuration"`
	Tenant        string           `json:"tenant,omitempty"`
}

type a2aMessage struct {
	MessageID string      `json:"messageId"`
	Role      string      `json:"role"`
	Parts     []a2aPart   `json:"parts"`
	Metadata  a2aMetadata `json:"metadata"`
	ContextID string      `json:"contextId,omitempty"`
	TaskID    string      `json:"taskId,omitempty"`
}

type a2aPart struct {
	Text      string `json:"text"`
	MediaType string `json:"mediaType"`
}

type a2aMetadata struct {
	Fusion a2aFusionMetadata `json:"fusion"`
}

type a2aFusionMetadata struct {
	MemorySummary      string `json:"memorySummary"`
	AgentReleaseID     string `json:"agentReleaseId"`
	AgentReleaseDigest string `json:"agentReleaseDigest"`
}

type a2aConfiguration struct {
	AcceptedOutputModes []string `json:"acceptedOutputModes"`
	HistoryLength       int      `json:"historyLength"`
}

func (client *Client) invokeJSONRPC(ctx context.Context, lock collaboration.AgentLock, input collaboration.InvokeInput, credential Credential) (collaboration.InvokeOutput, error) {
	method := "SendMessage"
	if lock.Streaming {
		method = "SendStreamingMessage"
	}
	requestBody := a2aJSONRPCRequest{
		JSONRPC: "2.0",
		ID:      input.InvocationID,
		Method:  method,
		Params:  sendMessageRequest(lock, input),
	}
	return client.send(ctx, lock.InterfaceURL, requestBody, lock, input, credential, lock.Streaming)
}

func (client *Client) invokeHTTPJSON(ctx context.Context, lock collaboration.AgentLock, input collaboration.InvokeInput, credential Credential) (collaboration.InvokeOutput, error) {
	operation := "message:send"
	if lock.Streaming {
		operation = "message:stream"
	}
	endpoint, err := appendOperation(lock.InterfaceURL, lock.Tenant, operation)
	if err != nil {
		return collaboration.InvokeOutput{}, collaboration.ErrInvocationFailed
	}
	return client.send(ctx, endpoint, sendMessageRequest(lock, input), lock, input, credential, lock.Streaming)
}

func sendMessageRequest(lock collaboration.AgentLock, input collaboration.InvokeInput) a2aSendMessageRequest {
	summary := ""
	if input.Memory != nil {
		summary = input.Memory.Text
	}
	return a2aSendMessageRequest{
		Message: a2aMessage{
			MessageID: input.InvocationID,
			Role:      "ROLE_USER",
			Parts:     []a2aPart{{Text: input.Instruction, MediaType: "text/plain"}},
			Metadata: a2aMetadata{
				Fusion: a2aFusionMetadata{
					MemorySummary:      summary,
					AgentReleaseID:     lock.ReleaseID,
					AgentReleaseDigest: lock.ReleaseDigest,
				},
			},
			ContextID: input.RemoteContextID,
			TaskID:    input.RemoteTaskID,
		},
		Configuration: a2aConfiguration{AcceptedOutputModes: []string{"text/plain"}, HistoryLength: 1},
		Tenant:        lock.Tenant,
	}
}

func (client *Client) send(ctx context.Context, endpoint string, value any, lock collaboration.AgentLock, input collaboration.InvokeInput, credential Credential, streaming bool) (collaboration.InvokeOutput, error) {
	body, err := json.Marshal(value)
	if err != nil {
		return collaboration.InvokeOutput{}, collaboration.ErrInvalid
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return collaboration.InvokeOutput{}, collaboration.ErrInvocationFailed
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	if streaming {
		request.Header.Set("Accept", "text/event-stream")
	}
	request.Header.Set("A2A-Version", lock.ProtocolVersion)
	if credential.Authorization != "" {
		request.Header.Set("Authorization", credential.Authorization)
	}
	for name, value := range credential.Headers {
		request.Header.Set(name, value)
	}
	response, err := client.http.Do(request)
	if err != nil {
		return collaboration.InvokeOutput{}, collaboration.ErrInvocationFailed
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		return collaboration.InvokeOutput{}, collaboration.ErrInvocationFailed
	}
	if streaming {
		return decodeSSE(io.LimitReader(response.Body, maxResponseBytes+1), input)
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil || len(raw) == 0 || len(raw) > maxResponseBytes {
		return collaboration.InvokeOutput{}, collaboration.ErrInvocationFailed
	}
	return decodePayload(raw, input)
}

func decodeSSE(reader io.Reader, input collaboration.InvokeInput) (collaboration.InvokeOutput, error) {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64<<10), maxResponseBytes)
	var result collaboration.InvokeOutput
	var consumed int
	for scanner.Scan() {
		line := scanner.Text()
		consumed += len(line) + 1
		if consumed > maxResponseBytes {
			return collaboration.InvokeOutput{}, collaboration.ErrInvocationFailed
		}
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" || payload == "[DONE]" {
			continue
		}
		decoded, err := decodePayloadAllowEmpty([]byte(payload), input)
		if err != nil {
			return collaboration.InvokeOutput{}, err
		}
		if decoded.Text != "" {
			if result.Text != "" && !strings.HasSuffix(result.Text, decoded.Text) {
				result.Text += "\n"
			}
			if !strings.HasSuffix(result.Text, decoded.Text) {
				result.Text += decoded.Text
			}
		}
		if decoded.Status != "" {
			result.Status = decoded.Status
		}
		if decoded.RemoteContextID != "" {
			result.RemoteContextID = decoded.RemoteContextID
		}
		if decoded.RemoteTaskID != "" {
			result.RemoteTaskID = decoded.RemoteTaskID
		}
	}
	if scanner.Err() != nil || strings.TrimSpace(result.Text) == "" {
		return collaboration.InvokeOutput{}, collaboration.ErrInvocationFailed
	}
	if result.Status == "" {
		result.Status = collaboration.SessionReady
	}
	return result, nil
}

func decodePayload(raw []byte, input collaboration.InvokeInput) (collaboration.InvokeOutput, error) {
	output, err := decodePayloadAllowEmpty(raw, input)
	if err != nil || strings.TrimSpace(output.Text) == "" {
		return collaboration.InvokeOutput{}, collaboration.ErrInvocationFailed
	}
	return output, nil
}

func decodePayloadAllowEmpty(raw []byte, input collaboration.InvokeInput) (collaboration.InvokeOutput, error) {
	var envelope map[string]any
	if json.Unmarshal(raw, &envelope) != nil {
		return collaboration.InvokeOutput{}, collaboration.ErrInvocationFailed
	}
	if rpcError, ok := envelope["error"].(map[string]any); ok && len(rpcError) > 0 {
		return collaboration.InvokeOutput{}, collaboration.ErrInvocationFailed
	}
	root := envelope
	if result, ok := envelope["result"].(map[string]any); ok {
		root = result
	}
	output := collaboration.InvokeOutput{Status: collaboration.SessionReady}
	collectProtocolState(root, &output)
	texts := make([]string, 0, 4)
	collectText(root, "", &texts)
	output.Text = strings.TrimSpace(strings.Join(uniqueStrings(texts), "\n"))
	if output.RemoteContextID == "" {
		output.RemoteContextID = input.RemoteContextID
	}
	if output.RemoteTaskID == "" {
		output.RemoteTaskID = input.RemoteTaskID
	}
	return output, nil
}

func collectProtocolState(value any, output *collaboration.InvokeOutput) {
	switch typed := value.(type) {
	case map[string]any:
		for key, child := range typed {
			switch key {
			case "contextId", "context_id":
				if text, ok := child.(string); ok && text != "" {
					output.RemoteContextID = text
				}
			case "taskId", "task_id", "id":
				if text, ok := child.(string); ok && text != "" && output.RemoteTaskID == "" {
					output.RemoteTaskID = text
				}
			case "state":
				if text, ok := child.(string); ok && (text == "TASK_STATE_INPUT_REQUIRED" || text == "INPUT_REQUIRED") {
					output.Status = collaboration.SessionInputRequired
				}
			}
			collectProtocolState(child, output)
		}
	case []any:
		for _, child := range typed {
			collectProtocolState(child, output)
		}
	}
}

func collectText(value any, parent string, texts *[]string) {
	switch typed := value.(type) {
	case map[string]any:
		for key, child := range typed {
			if key == "text" {
				if text, ok := child.(string); ok && strings.TrimSpace(text) != "" {
					*texts = append(*texts, strings.TrimSpace(text))
				}
				continue
			}
			if key == "message" || key == "task" || key == "status" || key == "statusUpdate" || key == "artifact" || key == "artifactUpdate" || key == "artifacts" || key == "parts" || key == "history" {
				collectText(child, key, texts)
			}
		}
	case []any:
		for _, child := range typed {
			collectText(child, parent, texts)
		}
	}
}

func appendOperation(baseURL, tenant, operation string) (string, error) {
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil {
		return "", errors.New("invalid A2A endpoint")
	}
	segments := []string{strings.TrimRight(parsed.Path, "/")}
	if tenant != "" {
		segments = append(segments, url.PathEscape(tenant))
	}
	segments = append(segments, operation)
	parsed.Path = strings.Join(segments, "/")
	return parsed.String(), nil
}

func validCredential(value Credential) bool {
	if strings.ContainsAny(value.Authorization, "\x00\r\n") {
		return false
	}
	for name, item := range value.Headers {
		canonical := http.CanonicalHeaderKey(strings.TrimSpace(name))
		if canonical == "" || canonical == "Host" || canonical == "Authorization" || canonical == "Content-Length" || canonical == "Transfer-Encoding" || strings.ContainsAny(item, "\x00\r\n") {
			return false
		}
	}
	return true
}

func uniqueStrings(values []string) []string {
	seen := map[string]struct{}{}
	result := make([]string, 0, len(values))
	for _, value := range values {
		if _, exists := seen[value]; exists {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}
