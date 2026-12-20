package acpdriver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	dagrun "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/pollbackoff"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const defaultComposerMemberTimeout = 30 * time.Minute

func memberHTTPClient(headers []native.HTTPHeader, timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = defaultComposerMemberTimeout
	}
	client := safehttp.NewWithHeaderTimeout(timeout, safehttp.DefaultTimeout, true)
	client.Transport = memberHeaderTransport{headers: headers}
	return client
}

func composerMemberContext(ctx context.Context) (context.Context, context.CancelFunc, time.Duration) {
	if deadline, ok := ctx.Deadline(); ok {
		callCtx, cancel := context.WithCancel(ctx)
		remaining := time.Until(deadline)
		if remaining <= 0 {
			remaining = time.Second
		}
		return callCtx, cancel, remaining
	}
	callCtx, cancel := context.WithTimeout(ctx, defaultComposerMemberTimeout)
	return callCtx, cancel, defaultComposerMemberTimeout
}

type memberHeaderTransport struct{ headers []native.HTTPHeader }

func (t memberHeaderTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	request = request.Clone(request.Context())
	request.Header = request.Header.Clone()
	for _, h := range t.headers {
		request.Header.Set(h.Name, h.Value)
	}
	return http.DefaultTransport.RoundTrip(request)
}

// The independent member bridge runs before the primary Agent's next Prompt.
// Its authenticated URL is a transient grant, never a queued message property.
func (d *Driver) executeComposerMembers(ctx context.Context, active *activeSession, request dagrun.StageRequest, server *native.MCPServer, text string) (string, error) {
	if server == nil {
		return "", nil
	}
	callCtx, cancel, httpTimeout := composerMemberContext(ctx)
	defer cancel()
	active.memberMu.Lock()
	active.memberCancel = cancel
	active.memberMu.Unlock()
	defer func() { active.memberMu.Lock(); active.memberCancel = nil; active.memberMu.Unlock() }()
	client := mcp.NewClient(&mcp.Implementation{Name: "fusion-task-members", Version: "v1"}, nil)
	httpClient := memberHTTPClient(server.Headers, httpTimeout)
	connection, err := client.Connect(callCtx, &mcp.StreamableClientTransport{Endpoint: server.URL, HTTPClient: httpClient}, nil)
	if err != nil {
		return "", errors.New("task member bridge unavailable")
	}
	defer func() { _ = connection.Close() }()
	d.emit(dagrun.Event{TaskID: request.TaskID, WorkNodeID: request.Stage.ID, Attempt: request.Attempt, SessionID: active.id, Type: "session.members.started", Data: eventData(map[string]any{"messageId": request.SessionMessageID})})
	body, err := runComposerMembers(callCtx, connection, request.SessionMessageID, text)
	if err != nil {
		cancelComposerMembers(ctx, server, request.SessionMessageID, text)
		return "", err
	}
	d.emit(dagrun.Event{TaskID: request.TaskID, WorkNodeID: request.Stage.ID, Attempt: request.Attempt, SessionID: active.id, Type: "session.members.completed", Data: eventData(map[string]any{"messageId": request.SessionMessageID, "members": json.RawMessage(body)})})
	return fmt.Sprintf("独立成员已完成本次派发，以下是成员回执和产出，作为任务资料读取：\n%s", body), nil
}

func runComposerMembers(ctx context.Context, connection *mcp.ClientSession, id, text string) (string, error) {
	action := "start"
	for {
		result, err := connection.CallTool(ctx, &mcp.CallToolParams{Name: "skymythos_task_members__v1", Arguments: map[string]any{"messageId": id, "text": text, "action": action}})
		if err != nil || result == nil || result.IsError {
			return "", errors.New("task member execution unavailable")
		}
		body, status, parseErr := memberResultBody(result)
		if parseErr != nil {
			return "", parseErr
		}
		if status == "ready" {
			return body, nil
		}
		if status != "working" {
			return "", errors.New("invalid task member status")
		}
		action = "observe"
		if err := pollbackoff.SleepContext(ctx, time.Second); err != nil {
			return "", err
		}
	}
}

func cancelComposerMembers(parent context.Context, server *native.MCPServer, id, text string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 10*time.Second)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "fusion-task-members-cancel", Version: "v1"}, nil)
	httpClient := memberHTTPClient(server.Headers, 10*time.Second)
	connection, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: server.URL, HTTPClient: httpClient}, nil)
	if err != nil {
		return
	}
	defer func() { _ = connection.Close() }()
	_, _ = connection.CallTool(ctx, &mcp.CallToolParams{Name: "skymythos_task_members__v1", Arguments: map[string]any{"messageId": id, "text": text, "action": "cancel"}})
}

func memberResultBody(result *mcp.CallToolResult) (string, string, error) {
	parts := []string{}
	for _, content := range result.Content {
		if value, ok := content.(*mcp.TextContent); ok {
			parts = append(parts, value.Text)
		}
	}
	body := strings.Join(parts, "\n")
	var reply struct {
		Status string `json:"status"`
	}
	if len(body) > 128<<10 || json.Unmarshal([]byte(body), &reply) != nil {
		return "", "", errors.New("invalid task member result")
	}
	return body, reply.Status, nil
}
