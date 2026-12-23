package acpbot

import (
	"context"
	"errors"
	"io"
	"slices"
	"syscall"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession/port"
	core "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness"
	harness "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness/acp"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	acp "github.com/coder/acp-go-sdk"
)

type Driver struct{ catalog harness.CodexModelCatalog }

// New 由组合根装配；只读同版本目录，未知或损坏输入拒绝构造。
func New(path string) (port.Driver, error) {
	c, err := harness.LoadCodexModelCatalog(path)
	return &Driver{catalog: c}, err
}
func (d *Driver) Prepare(home, id string, model native.Model, instructions string) error {
	if model.ContextWindowTokens < 0 || model.MaxOutputTokens < 0 {
		return errors.New("invalid model token capacities")
	}
	for _, input := range model.InputModalities {
		if input != "text" && input != "image" {
			return errors.New("invalid model input modality")
		}
	}
	return d.catalog.Prepare(home, id, nativeModel(model), instructions)
}
func (d *Driver) Environment(home, id string, model native.Model, commands map[string]string, instructions string) []string {
	return harness.BotEnvironment(home, id, nativeModel(model), commands, d.catalog, instructions)
}
func (d *Driver) Fingerprint(id string, model native.Model, servers []native.MCPServer, credentials []native.GitCredential, lark ...[]native.LarkCLIConnection) string {
	return connectionFingerprint(id, model, servers, credentials, lark...)
}
func nativeModel(m native.Model) core.Model {
	return core.Model{ProviderID: m.ProviderID, ModelID: m.ModelID, Protocol: m.Protocol, BaseURL: m.BaseURL, APIKey: m.APIKey, ContextWindowTokens: capacity(m.ContextWindowTokens), MaxOutputTokens: capacity(m.MaxOutputTokens), InputModalities: slices.Clone(m.InputModalities)}
}
func capacity(n int) uint64 {
	if n <= 0 {
		return 0
	}
	return uint64(n)
}

func (d *Driver) Open(ctx context.Context, in port.Open, observer port.Observer) (port.Session, error) {
	if err := harness.PrepareCoordinatorTools(in.Home, in.RuntimeID, in.ProjectCoordinator); err != nil {
		return nil, &port.StartupError{Stage: "prepare", Cause: err}
	}
	environment, err := harness.CoordinatorEnvironment(in.Command.Env, in.RuntimeID, in.ProjectCoordinator)
	if err != nil {
		return nil, &port.StartupError{Stage: "prepare", Cause: err}
	}
	in.Command.Env = environment
	servers, err := harness.NativeMCPServers(in.MCPServers)
	if err != nil {
		return nil, &port.StartupError{Stage: "command", Cause: err}
	}
	command := in.Command
	stdin, err := command.StdinPipe()
	if err != nil {
		return nil, &port.StartupError{Stage: "command", Cause: err}
	}
	stdout, err := command.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, &port.StartupError{Stage: "command", Cause: err}
	}
	if err := in.Start(command); err != nil {
		_ = stdin.Close()
		return nil, &port.StartupError{Stage: "command", Cause: err}
	}
	s := &Session{runtimeID: in.RuntimeID, protocol: string(in.Model.Protocol), subscription: in.Model.SubscriptionRevision != "", current: observer.Current}
	callbacks := NewClient(in.RuntimeID, &s.configuration, observer, func() string { return s.id })
	var input io.Reader = stdout
	if !in.Sidecar {
		input = newQuestionACPReader(stdout)
	}
	if err := s.initialize(ctx, in, servers, callbacks, stdin, input); err != nil {
		_ = stdin.Close()
		_ = syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
		return nil, err
	}
	return s, nil
}

func (s *Session) initialize(ctx context.Context, in port.Open, servers []acp.McpServer, callbacks acp.Client, stdin io.Writer, stdout io.Reader) error {
	name := "fusion-development-agent-session"
	if in.Sidecar {
		name = "fusion-development-agent-sidecar"
	}
	client, initialized, err := harness.Connect(ctx, callbacks, stdin, stdout, harness.ClientProfile{Name: name, Version: "1", FormQuestions: in.Questions, SessionFailures: true})
	s.client = client
	if err != nil {
		return &port.StartupError{Stage: "initialize", Cause: err}
	}
	s.capabilities = initialized.AgentCapabilities
	if in.Model.SubscriptionRevision == "" || in.Model.ProviderID == native.OpenAISubscriptionProvider {
		if err := harness.AuthenticateGateway(ctx, s.client, in.RuntimeID, in.LocalCLI, in.Model.BaseURL, "openai", map[string]string{"Authorization": "Bearer " + in.Model.APIKey}); err != nil {
			return &port.StartupError{Stage: "authenticate", Cause: err}
		}
	}
	var created acp.NewSessionResponse
	if in.NativeID != "" {
		if !harness.CanResumeACP(s.capabilities) {
			return &port.StartupError{Stage: "load", Cause: errors.New("ACP runtime cannot load the persisted session")}
		}
		created, err = s.restore(ctx, in, servers)
		s.id = in.NativeID
	} else {
		meta := harness.CoordinatorSessionMeta(in.RuntimeID, in.ProjectCoordinator)
		if in.Sidecar {
			meta = harness.SidecarSessionMeta(in.RuntimeID, in.LocalCLI)
			if in.DiagnosticCodeMode && in.RuntimeID == "claude" {
				meta["claudeCode"].(map[string]any)["options"].(map[string]any)["allowedTools"] = []string{"mcp__skymythos-platform__diagnostic_execute__v1"}
			}
		}
		created, err = s.client.NewSession(ctx, acp.NewSessionRequest{Cwd: in.WorkDir, McpServers: servers, Meta: meta})
		s.id = string(created.SessionId)
	}
	stage := "new"
	if in.NativeID != "" {
		stage = "load"
	}
	if err != nil {
		return &port.StartupError{Stage: stage, Cause: err}
	}
	if s.id == "" {
		return &port.StartupError{Stage: stage, Cause: errors.New("empty ACP session ID")}
	}
	s.configuration.Mu.Lock()
	s.configuration.Options = created.ConfigOptions
	s.configuration.Modes = created.Modes
	s.configuration.Mu.Unlock()
	return nil
}

// restore 在 DSH 发布恢复会话前采用本次冻结配置，避免旧模型已不在单模型目录中。
func (s *Session) restore(ctx context.Context, in port.Open, servers []acp.McpServer) (acp.NewSessionResponse, error) {
	if in.RuntimeID != "deepseek" || s.capabilities.SessionCapabilities.Resume == nil {
		return harness.RestoreACP(ctx, s.client, s.capabilities, in.NativeID, in.WorkDir, servers, harness.CoordinatorSessionMeta(in.RuntimeID, in.ProjectCoordinator))
	}
	resumed, err := s.client.ResumeSession(ctx, acp.ResumeSessionRequest{
		SessionId: acp.SessionId(in.NativeID), Cwd: in.WorkDir, McpServers: servers,
		Meta: map[string]any{"fusion.io/model-on-resume": true},
	})
	return acp.NewSessionResponse{SessionId: acp.SessionId(in.NativeID), ConfigOptions: resumed.ConfigOptions, Modes: resumed.Modes}, err
}
