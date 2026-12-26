package application

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration/managedruntime"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	contentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/chatcontent"
)

func (c managedRoleExecutionClient) Cancel(ctx context.Context, principal identity.Principal, workspaceID, conversationID, executionID string, target *collaboration.ExecutionTarget) error {
	if principal.SubjectID == "" || !principal.CanAccessWorkspace(workspaceID) || strings.TrimSpace(conversationID) == "" || strings.TrimSpace(executionID) == "" {
		return collaboration.ErrForbidden
	}
	return c.requestCancel(ctx, principal, workspaceID, conversationID, executionID, target)
}

func (c managedRoleExecutionClient) requestCancel(ctx context.Context, principal identity.Principal, workspaceID, conversationID, executionID string, target *collaboration.ExecutionTarget) error {
	access, err := c.targetAccess(ctx, principal, target)
	if err != nil {
		return managedruntime.ErrUnavailable
	}
	base, err := url.Parse(access.BaseURL)
	if err != nil {
		return managedruntime.ErrUnavailable
	}
	base.Path, base.RawPath, base.RawQuery, base.Fragment = managedrole.CancelPath, "", "", ""
	raw, _ := json.Marshal(managedrole.GetRequest{WorkspaceID: workspaceID, ConversationID: conversationID, ExecutionID: executionID})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base.String(), bytes.NewReader(raw))
	if err != nil {
		return managedruntime.ErrInvalid
	}
	req.Header.Set("X-Forwarded-User", principal.SubjectID)
	req.Header.Set("X-Fusion-Runtime-Generation", strconv.FormatUint(access.Generation, 10))
	if access.BearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+access.BearerToken)
	}
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{Timeout: 20 * time.Second}
	if c.client != nil {
		client = *c.client
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err := client.Do(req)
	if err != nil {
		return managedruntime.ErrUnavailable
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusAccepted && response.StatusCode != http.StatusOK {
		return managedruntime.ErrUnavailable
	}
	// 取消响应只证明命令已接收；模型租约须等 Get 的真实终态且 learning 已退出。
	return nil
}

// Reconcile 收束撤权后仍可能在运行的原执行。它是固定目标的窄能力：
//   - 只作用于持久化的原目标（owner + 环境标识 + generation），原环境不可达或已重建则 ErrUnavailable，
//     绝不解析当前环境替代；没有原目标证据的历史执行同样 ErrUnavailable（未知，不猜测）；
//   - 不做 CanAccessWorkspace 前置检查——撤销 workspace 访问恰是本能力的使用场景——
//     因此只请求取消并只读状态，绝不返回输出文本、不 Start；
//   - 先请求取消（失败只影响收束速度），再读取状态；取消被受理不等于终态，状态才是依据。
func (c managedRoleExecutionClient) Reconcile(ctx context.Context, owner identity.Principal, workspaceID, conversationID, executionID string, target *collaboration.ExecutionTarget) (managedruntime.State, error) {
	if owner.SubjectID == "" || strings.TrimSpace(workspaceID) == "" || strings.TrimSpace(conversationID) == "" || strings.TrimSpace(executionID) == "" {
		return "", collaboration.ErrForbidden
	}
	if _, err := c.targetAccess(ctx, owner, target); err != nil {
		return "", err
	}
	_ = c.requestCancel(ctx, owner, workspaceID, conversationID, executionID, target)
	execution, err := c.readExecution(ctx, owner, workspaceID, conversationID, executionID, target)
	if err != nil {
		return "", err
	}
	return execution.State, nil
}

func (c managedRoleExecutionClient) requestWithAccess(ctx context.Context, principal identity.Principal, access runtimeAccess, method, endpoint string, query url.Values, body io.Reader) (managedruntime.Execution, error) {
	base, err := url.Parse(access.BaseURL)
	if err != nil {
		return managedruntime.Execution{}, managedruntime.ErrUnavailable
	}
	base.Path, base.RawPath, base.RawQuery, base.Fragment = endpoint, "", query.Encode(), ""
	req, err := http.NewRequestWithContext(ctx, method, base.String(), body)
	if err != nil {
		return managedruntime.Execution{}, managedruntime.ErrInvalid
	}
	req.Header.Set("X-Forwarded-User", principal.SubjectID)
	req.Header.Set("X-Fusion-Runtime-Generation", strconv.FormatUint(access.Generation, 10))
	if access.BearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+access.BearerToken)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := http.Client{Timeout: 20 * time.Second}
	if c.client != nil {
		client = *c.client
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err := client.Do(req)
	if err != nil {
		return managedruntime.Execution{}, managedruntime.ErrUnavailable
	}
	defer func() { _ = response.Body.Close() }()
	return decodeManagedExecution(response, method, query)
}

func legacyManagedResultContent(result managedrole.Execution) []contentv1.Part {
	artifacts := make([]contentv1.Artifact, 0, len(result.UIArtifacts))
	for _, artifact := range result.UIArtifacts {
		artifacts = append(artifacts, contentv1.Artifact{ToolCallID: artifact.ToolCallID, Candidate: artifact.Candidate})
	}
	return chatcontent.FromResult(result.Text, artifacts)
}

type roleAgentExecutionRouter struct {
	external collaboration.Invoker
	managed  collaboration.AsyncInvoker
}

func (r roleAgentExecutionRouter) Invoke(ctx context.Context, principal identity.Principal, lock collaboration.AgentLock, input collaboration.InvokeInput) (collaboration.InvokeOutput, error) {
	if lock.ExecutionKind == assetlibrary.AgentExecutionManagedRole {
		return r.managed.Invoke(ctx, principal, lock, input)
	}
	if lock.ExecutionKind != "" && lock.ExecutionKind != assetlibrary.AgentExecutionA2A {
		return collaboration.InvokeOutput{}, collaboration.ErrInvalid
	}
	return r.external.Invoke(ctx, principal, lock, input)
}

func (r roleAgentExecutionRouter) Poll(ctx context.Context, principal identity.Principal, lock collaboration.AgentLock, input collaboration.InvokeInput) (collaboration.InvokeOutput, error) {
	if lock.ExecutionKind != assetlibrary.AgentExecutionManagedRole {
		return collaboration.InvokeOutput{}, collaboration.ErrInvalid
	}
	return r.managed.Poll(ctx, principal, lock, input)
}

func (r roleAgentExecutionRouter) Reconcile(ctx context.Context, principal identity.Principal, lock collaboration.AgentLock, input collaboration.InvokeInput) (collaboration.ReconcileState, error) {
	if lock.ExecutionKind != assetlibrary.AgentExecutionManagedRole {
		return "", collaboration.ErrInvalid
	}
	reconciler, ok := r.managed.(collaboration.ExecutionReconciler)
	if !ok {
		return "", collaboration.ErrExecutionUnavailable
	}
	return reconciler.Reconcile(ctx, principal, lock, input)
}

func (r roleAgentExecutionRouter) Cancel(ctx context.Context, principal identity.Principal, lock collaboration.AgentLock, input collaboration.InvokeInput) error {
	if lock.ExecutionKind != assetlibrary.AgentExecutionManagedRole {
		return collaboration.ErrInvalid
	}
	cancel, ok := r.managed.(collaboration.CancelInvoker)
	if !ok {
		return collaboration.ErrExecutionUnavailable
	}
	return cancel.Cancel(ctx, principal, lock, input)
}

type runtimeAccess struct {
	BaseURL     string
	Generation  uint64
	BearerToken string
}

func validManagedEndpoint(base *url.URL) bool {
	return (base.Scheme == "http" || base.Scheme == "https") && base.Host != "" && base.User == nil
}
func decodeManagedExecution(response *http.Response, method string, query url.Values) (managedruntime.Execution, error) {
	// Do not include response bodies or transport URLs in errors: the request
	// carries short-lived model/capability credentials.
	data, ok := readManagedExecutionBody(response)
	if !ok {
		return managedruntime.Execution{}, managedruntime.ErrUnavailable
	}
	var result managedrole.Execution
	if json.Unmarshal(data, &result) != nil || result.Validate() != nil {
		return managedruntime.Execution{}, managedruntime.ErrUnavailable
	}
	if method == http.MethodGet && result.ExecutionID != query.Get("executionId") {
		return managedruntime.Execution{}, managedruntime.ErrUnavailable
	}
	content := result.Content
	if content == nil && result.State == managedrole.StateCompleted {
		content = legacyManagedResultContent(result)
	}
	return managedruntime.Execution{Content: content, UIArtifacts: result.UIArtifacts, ID: result.ExecutionID, State: managedruntime.State(result.State), Text: result.Text, LearningPending: result.LearningPending}, nil
}

func readManagedExecutionBody(response *http.Response) ([]byte, bool) {
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, false
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, managedrole.MaxBody+1))
	return data, err == nil && len(data) <= managedrole.MaxBody
}

func validManagedTarget(p identity.Principal, t *collaboration.ExecutionTarget) bool {
	return t != nil && p.SubjectID != "" && t.OwnerID == p.SubjectID && t.Valid() && t.Kind != collaboration.ExecutionTargetMachine
}
