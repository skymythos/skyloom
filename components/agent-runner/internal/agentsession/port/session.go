// Package port 由会话业务定义原生执行所需的最小能力，不依赖 ACP SDK。
package port

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

// Factory 在组合根注入；目录加载失败仍发生在 Manager 构造期间。
type Factory func(string) (Driver, error)

// Driver 消费已授权的 Bot 输入；不持有队列、业务执行身份或持久仓储。
type Driver interface {
	Prepare(home, runtimeID string, model native.Model, questionInstructions string) error
	Environment(home, runtimeID string, model native.Model, commands map[string]string, questionInstructions string) []string
	Fingerprint(runtimeID string, model native.Model, servers []native.MCPServer, credentials []native.GitCredential, lark ...[]native.LarkCLIConnection) string
	SupportsReadOnlyDiagnostic(runtimeID, protocol string, command []string, nativeCommand string) bool
	Open(ctx context.Context, input Open, observer Observer) (Session, error)
}

// Session 隐藏原生协议连接与选项状态；业务仍负责运行、审批、持久化和回收时机。
type Session interface {
	ID() string
	CanResume() bool
	CanSteer() bool
	Steer(context.Context, native.InputRequest) native.InputReceipt
	Prompt(context.Context, string) (Result, error)
	Cancel(context.Context) error
	SelectModel(context.Context, string, bool) error
	ProbeModel(context.Context, string) error
	SelectActionMode(context.Context, string) error
	SelectWorkMode(context.Context, string) error
	SelectThinking(context.Context, *native.ThinkingSelection) error
	Configuration() *native.SessionConfiguration
}

// Open 只携带本次启动已经确认的输入；Start 将进程接入现有退出回收。
type Open struct {
	RuntimeID, WorkDir, NativeID string
	Home                         string
	ProjectCoordinator           bool
	Command                      *exec.Cmd
	Model                        native.Model
	LocalCLI, Sidecar, Questions bool
	DiagnosticCodeMode           bool
	MCPServers                   []native.MCPServer
	Start                        func(*exec.Cmd) error
}

// Observer 的回调由业务实现；驱动不能代替业务批准权限或创建业务问题。
type Observer struct {
	Current    func() *Turn
	Permission func(context.Context, Permission) (*string, error)
	Question   func(context.Context, Question) (Answer, error)
}

type MCPServerToolPolicy struct {
	Default string
	Tools   map[string]string
}

type Turn struct {
	ID              string
	Emit            func(native.Event) error
	Secrets         []string
	MCPServers      []native.MCPToolIdentity
	ReadOnlyMCP     map[string]map[string]bool
	MCPToolPolicies map[string]MCPServerToolPolicy
	Ready           func() bool
}

type Permission struct {
	Title, Kind  string
	ToolCallID   string
	ToolName     string
	Reason       string
	InputSHA256  string
	Input        string
	MCP          *native.MCPToolIdentity
	ReadOnlyMCP  bool
	UntrustedMCP bool
	PolicyHint   string
	Options      []native.PermissionOption
}
type Question struct {
	CallID              json.RawMessage
	ToolCallID, Message string
	Schema              json.RawMessage
}

// Answer 只返回业务问题的结果；协议动作和扩展 metadata 由驱动编码。
type Answer struct {
	QuestionID, State string
	Content           map[string]any
}
type Result struct {
	RawUsage                                 json.RawMessage
	Status                                   string
	Completed, Cancelled, HasUsage, Planning bool
	InputTokens, OutputTokens                int
	Failure                                  *native.Event
}

// StartupError 保留原业务诊断阶段和底层原因，不将协议错误分类交给业务猜测。
type StartupError struct {
	Stage string
	Cause error
}

func (e *StartupError) Error() string { return e.Cause.Error() }
func (e *StartupError) Unwrap() error { return e.Cause }

var ErrQuestionUnavailable = errors.New("question could not be created")
