package acpharness

import (
	"context"
	"io"

	acp "github.com/coder/acp-go-sdk"
)

// ClientProfile 只声明本连接实际实现的能力；三类业务的权限决定仍由各自回调负责。
type ClientProfile struct {
	Name, Title, Version  string
	GatewayAuthentication bool
	FormQuestions         bool
	SessionFailures       bool
}

// Connect 在具体驱动内部完成协议握手，不向业务暴露 client 构造与 initialize 顺序。
func Connect(ctx context.Context, handler acp.Client, input io.Writer, output io.Reader, profile ClientProfile) (*acp.ClientSideConnection, acp.InitializeResponse, error) {
	client := acp.NewClientSideConnection(handler, input, output)
	info := &acp.Implementation{Name: profile.Name, Version: profile.Version}
	if profile.Title != "" {
		info.Title = &profile.Title
	}
	initialized, err := client.Initialize(ctx, acp.InitializeRequest{ProtocolVersion: 1, ClientCapabilities: clientCapabilities(profile), ClientInfo: info})
	return client, initialized, err
}
func clientCapabilities(profile ClientProfile) acp.ClientCapabilities {
	caps := acp.ClientCapabilities{}
	if profile.GatewayAuthentication {
		caps.Auth = acp.AuthCapabilities{Meta: map[string]any{"gateway": true}}
	}
	if profile.FormQuestions {
		caps.Elicitation = &acp.ElicitationCapabilities{Form: &acp.ElicitationFormCapabilities{}}
	}
	if profile.SessionFailures {
		caps.Meta = map[string]any{"jetbrains": map[string]any{"air": map[string]any{"version": 1, "capabilities": []string{"sessionFailure"}}}}
	}
	return caps
}
