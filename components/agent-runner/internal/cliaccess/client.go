// Package cliaccess 以父 Runner 身份换取当前 Attempt 的个人连接临时租约。
package cliaccess

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"time"

	agentbot "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

type Client struct {
	Endpoint, Bearer, ConnectionID, WorkspaceID string
}

// Resolve 校验控制面返回的个人连接；历史显式选择仍只接受该单连接；重定向和错误体不传给 Agent。
func (c *Client) Resolve(ctx context.Context, scope runnerv1.TaskCLIRequest) ([]agentbot.LarkCLIConnection, error) {
	if c == nil || c.Bearer == "" {
		return nil, errors.New("task CLI configuration unavailable")
	}
	if !validEndpoint(c.Endpoint) {
		return nil, errors.New("invalid task CLI endpoint")
	}
	scope.WorkspaceID = c.WorkspaceID
	if !scope.Valid() {
		return nil, errors.New("invalid task CLI execution scope")
	}
	body, err := json.Marshal(scope)
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+c.Bearer)
	request.Header.Set("Content-Type", "application/json")
	client := http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	if err != nil {
		return nil, errors.New("task CLI authorization unavailable")
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return nil, errors.New("task CLI execution unauthorized")
	}
	return decodeConnections(response.Body, c.ConnectionID)
}

func validEndpoint(endpoint string) bool {
	parsed, err := url.Parse(endpoint)
	return err == nil && parsed.Host != "" && parsed.User == nil && parsed.RawQuery == "" && parsed.Fragment == "" && (parsed.Scheme == "http" || parsed.Scheme == "https")
}

func decodeConnections(body io.Reader, selected string) ([]agentbot.LarkCLIConnection, error) {
	encoded, err := io.ReadAll(io.LimitReader(body, 65537))
	if err != nil || len(encoded) > 65536 {
		return nil, errors.New("invalid task CLI authorization response")
	}
	var connections []agentbot.LarkCLIConnection
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&connections) != nil || decoder.Decode(new(any)) != io.EOF || agentbot.ValidateLarkCLIConnections(connections) != nil {
		return nil, errors.New("invalid task CLI authorization response")
	}
	if selected != "" && (len(connections) != 1 || connections[0].ID != selected) {
		return nil, errors.New("invalid task CLI authorization response")
	}
	return connections, nil
}
