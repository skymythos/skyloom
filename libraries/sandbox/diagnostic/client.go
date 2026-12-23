package sandboxdiagnostic

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
)

// Client 使用调用者配置的 HTTP 客户端及 mTLS；不执行发现或读取 Agent Card。
type Client struct {
	HTTP      *http.Client
	collector Collector
}

// Diagnose 将请求发送到 HTTPS IP 地址，并仅将 completed 任务解码为成功报告。
// 例如 https://10.0.0.2:9443/a2a 合法，域名或含查询参数的地址在发送前拒绝；ctx 取消会中断 HTTP 请求。
func (c *Client) Diagnose(ctx context.Context, endpoint string, request Request) (Report, error) {
	if err := validateRequest(request); err != nil {
		return Report{}, err
	}
	task, err := c.diagnosticTask(ctx, endpoint, request)
	if err != nil {
		return Report{}, err
	}
	report, err := taskReport(task)
	if err == nil && report.Target != request.Target {
		return Report{}, fmt.Errorf("diagnostic target mismatch")
	}
	return report, err
}

// GetTask 读取任务快照；服务端使用存储的原请求重新授权，不信任调用者重传的目标。
func (c *Client) GetTask(ctx context.Context, endpoint string, request Request) (Task, error) {
	return c.call(ctx, endpoint, request, "GetTask", taskParams{ID: request.DelegationID})
}

// CancelTask 请求取消指定任务；返回 canceled 表示已发出取消信号，不保证执行器已退出。
// 已完成任务不能再取消，将返回 JSONRPC 错误。
func (c *Client) CancelTask(ctx context.Context, endpoint string, request Request) (Task, error) {
	return c.call(ctx, endpoint, request, "CancelTask", taskParams{ID: request.DelegationID})
}

func (c *Client) call(ctx context.Context, endpoint string, request Request, method string, params any) (Task, error) {
	httpRequest, err := buildRPCRequest(ctx, endpoint, request, method, params)
	if err != nil {
		return Task{}, err
	}
	var client *http.Client
	if c != nil {
		client = c.HTTP
	}
	// 禁止重定向，防止内部模型配置离开已授权的目标 IP。
	copyClient := safehttp.CloneWithTimeout(client, safehttp.DefaultTimeout, true)
	response, err := copyClient.Do(httpRequest)
	if err != nil {
		return Task{}, fmt.Errorf("diagnostic transport failed: %w", err)
	}
	// 响应读取错误单独返回，关闭只负责释放连接，不能覆盖读取及协议错误。
	defer func() { _ = response.Body.Close() }()
	id, _ := json.Marshal(request.DelegationID)
	return decodeResponse(response, id, request)
}

func buildRPCRequest(ctx context.Context, endpoint string, request Request, method string, params any) (*http.Request, error) {
	if err := validateEndpoint(endpoint); err != nil {
		return nil, err
	}
	if err := validateIdentifiers([]string{request.DelegationID, request.UserID, request.ContextID}); err != nil {
		return nil, err
	}
	body, err := json.Marshal(struct {
		JSONRPC string `json:"jsonrpc"`
		ID      string `json:"id"`
		Method  string `json:"method"`
		Params  any    `json:"params"`
	}{"2.0", request.DelegationID, method, params})
	if err != nil || len(body) > maxBodyBytes {
		return nil, fmt.Errorf("diagnostic request too large")
	}
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("invalid diagnostic endpoint")
	}
	httpRequest.Header.Set("Content-Type", "application/json")
	httpRequest.Header.Set("Accept", "application/json")
	httpRequest.Header.Set("A2A-Version", "1.0")
	httpRequest.Header.Set(UserHeader, request.UserID)
	return httpRequest, nil
}

func decodeResponse(response *http.Response, id json.RawMessage, request Request) (Task, error) {
	if response.StatusCode != http.StatusOK {
		return Task{}, fmt.Errorf("diagnostic HTTP status %d", response.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, maxBodyBytes+1))
	if err != nil || len(raw) > maxBodyBytes {
		return Task{}, fmt.Errorf("invalid diagnostic response size")
	}
	var envelope rpcResponse
	if json.Unmarshal(raw, &envelope) != nil || envelope.JSONRPC != "2.0" || !bytes.Equal(envelope.ID, id) {
		return Task{}, fmt.Errorf("invalid diagnostic RPC response")
	}
	if envelope.Error != nil {
		return Task{}, envelope.Error
	}
	return decodeTask(envelope.Result, request)
}

func decodeTask(result json.RawMessage, request Request) (Task, error) {
	var wrapped struct {
		Task json.RawMessage `json:"task"`
	}
	if json.Unmarshal(result, &wrapped) != nil {
		return Task{}, fmt.Errorf("invalid diagnostic result")
	}
	if len(wrapped.Task) > 0 {
		result = wrapped.Task
	}
	var task Task
	if json.Unmarshal(result, &task) != nil || task.ID != request.DelegationID || task.ContextID != request.ContextID {
		return Task{}, fmt.Errorf("diagnostic task binding mismatch")
	}
	switch task.Status.State {
	case stateWorking, stateCompleted, stateFailed, stateCanceled:
		return task, nil
	default:
		return Task{}, fmt.Errorf("invalid diagnostic task state")
	}
}

func validateEndpoint(endpoint string) error {
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Scheme != "https" || parsed.User != nil || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
		return fmt.Errorf("diagnostic endpoint must be an HTTPS IP address")
	}
	if net.ParseIP(parsed.Hostname()) == nil || parsed.Opaque != "" {
		return fmt.Errorf("diagnostic endpoint must use an IP literal")
	}
	return nil
}
