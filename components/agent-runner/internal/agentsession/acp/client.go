package acpbot

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession/port"
	harness "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness/acp"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	acp "github.com/coder/acp-go-sdk"
)

type toolSnapshot struct {
	Title, Status string
	Data          json.RawMessage
	Truncation    toolTruncation
	MCP           *native.MCPToolIdentity
}
type turnState struct {
	mu         sync.Mutex
	tools      map[string]toolSnapshot
	mcpServers []native.MCPToolIdentity
	secrets    []string
}

// Client 把原生通知转成消费方事件；缓存仅用于当前 turn 的稀疏工具更新。
type Client struct {
	runtimeID     string
	configuration *harness.Configuration
	observer      port.Observer
	sessionID     func() string
	mu            sync.Mutex
	turnID        string
	state         *turnState
}

func NewClient(runtimeID string, configuration *harness.Configuration, observer port.Observer, sessionID func() string) *Client {
	return &Client{runtimeID: runtimeID, configuration: configuration, observer: observer, sessionID: sessionID}
}
func (c *Client) current() *port.Turn {
	if c.observer.Current == nil {
		return nil
	}
	return c.observer.Current()
}
func (c *Client) turn(t *port.Turn) *turnState {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state == nil || c.turnID != t.ID {
		c.turnID = t.ID
		c.state = &turnState{tools: map[string]toolSnapshot{}, mcpServers: t.MCPServers, secrets: t.Secrets}
	}
	return c.state
}
func (c *Client) RequestPermission(ctx context.Context, in acp.RequestPermissionRequest) (acp.RequestPermissionResponse, error) {
	if c.observer.Permission == nil {
		return acp.RequestPermissionResponse{Outcome: acp.NewRequestPermissionOutcomeCancelled()}, nil
	}
	p := c.buildPermissionRequest(in)
	id, err := c.observer.Permission(ctx, p)
	if err != nil {
		return acp.RequestPermissionResponse{}, err
	}
	if id == nil {
		return acp.RequestPermissionResponse{Outcome: acp.NewRequestPermissionOutcomeCancelled()}, nil
	}
	return acp.RequestPermissionResponse{Outcome: acp.NewRequestPermissionOutcomeSelected(acp.PermissionOptionId(*id))}, nil
}

func (c *Client) ReadTextFile(context.Context, acp.ReadTextFileRequest) (acp.ReadTextFileResponse, error) {
	return acp.ReadTextFileResponse{}, acp.NewMethodNotFound(acp.ClientMethodFsReadTextFile)
}

func (c *Client) WriteTextFile(context.Context, acp.WriteTextFileRequest) (acp.WriteTextFileResponse, error) {
	return acp.WriteTextFileResponse{}, acp.NewMethodNotFound(acp.ClientMethodFsWriteTextFile)
}

func (c *Client) CreateTerminal(context.Context, acp.CreateTerminalRequest) (acp.CreateTerminalResponse, error) {
	return acp.CreateTerminalResponse{}, acp.NewMethodNotFound(acp.ClientMethodTerminalCreate)
}

func (c *Client) KillTerminal(context.Context, acp.KillTerminalRequest) (acp.KillTerminalResponse, error) {
	return acp.KillTerminalResponse{}, acp.NewMethodNotFound(acp.ClientMethodTerminalKill)
}

func (c *Client) TerminalOutput(context.Context, acp.TerminalOutputRequest) (acp.TerminalOutputResponse, error) {
	return acp.TerminalOutputResponse{}, acp.NewMethodNotFound(acp.ClientMethodTerminalOutput)
}

func (c *Client) ReleaseTerminal(context.Context, acp.ReleaseTerminalRequest) (acp.ReleaseTerminalResponse, error) {
	return acp.ReleaseTerminalResponse{}, acp.NewMethodNotFound(acp.ClientMethodTerminalRelease)
}

func (c *Client) WaitForTerminalExit(context.Context, acp.WaitForTerminalExitRequest) (acp.WaitForTerminalExitResponse, error) {
	return acp.WaitForTerminalExitResponse{}, acp.NewMethodNotFound(acp.ClientMethodTerminalWaitForExit)
}

var _ acp.Client = (*Client)(nil)
