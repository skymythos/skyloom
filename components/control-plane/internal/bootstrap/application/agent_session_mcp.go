package application

import (
	"context"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/clibroker"
	"net"
	"strconv"
	"strings"

	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/sessionmcp"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/sessionmodel"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// 凭据注册表属于当前进程，因此开发机必须回连签发它的副本。
func newAgentSessionMCP(instanceIP, listenAddress string) (*sessionmcp.Registry, error) {
	baseURL, err := agentSessionInternalURL(instanceIP, listenAddress)
	if err != nil {
		return nil, err
	}
	return sessionmcp.New(baseURL)
}

func newAgentSessionCLI(instanceIP, listenAddress string) (*clibroker.Registry, error) {
	baseURL, err := agentSessionInternalURL(instanceIP, listenAddress)
	if err != nil {
		return nil, err
	}
	return clibroker.New(baseURL)
}

func agentSessionInternalURL(instanceIP, listenAddress string) (string, error) {
	ip := net.ParseIP(strings.TrimSpace(instanceIP))
	_, port, err := net.SplitHostPort(listenAddress)
	number, portErr := strconv.Atoi(port)
	if ip == nil || ip.IsUnspecified() || err != nil || portErr != nil || number < 1 || number > 65535 {
		return "", sessionmcp.ErrInvalidConfig
	}
	return "http://" + net.JoinHostPort(ip.String(), port), nil
}

func newAgentSessionModels(modelProxy *managed.ModelProxy) sessionmodel.Proxy {
	return sessionmodel.Proxy{ModelProxy: modelProxy}
}

// cloudCapabilityBridge 只打开云端平台工具；空注册表返回明确不可用。
type cloudCapabilityBridge struct{ registry *sessionmcp.Registry }

func (b cloudCapabilityBridge) Open(ctx context.Context, p iam.Principal, conversation, turn, ws string, tools []agentruntime.RuntimeTool) (native.MCPServer, func(), error) {
	if machine, _ := executionenvironment.Selected(ctx); machine != "" {
		return native.MCPServer{}, nil, workspaceagent.ErrCapabilityUnavailable
	}
	if b.registry == nil {
		return native.MCPServer{}, nil, workspaceagent.ErrCapabilityUnavailable
	}
	return b.registry.Open(ctx, p, conversation, turn, ws, tools)
}
