package acpdriver

import (
	"context"
	"fmt"
	"slices"
	"strings"

	agentdriver "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/driver"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/sessiongateway"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

// ownerAccess 仅连接已有 sessiongateway owner，不创建第二份进程或会话状态。
type ownerAccess struct {
	Gateway        *sessiongateway.Manager
	NativeCommands map[string]string
	Bridge         string
	PersonalCLI    bool
}

// ownerAttachment 是已有 owner 的 socket 与本次进程环境，不负责释放 owner。
type ownerAttachment struct {
	ProviderSocket string
	TerminalSocket string
	Environment    []string
}

// Enabled 保留两种原生 owner 的不同隔离与个人租约条件。
func (o ownerAccess) Enabled(runtimeID string) bool {
	if o.Gateway == nil || o.NativeCommands[runtimeID] == "" || o.Bridge == "" {
		return false
	}
	switch runtimeID {
	case "codex":
		return true
	case "claude":
		return !o.PersonalCLI
	default:
		return false
	}
}

// Environment 禁止子进程继承控制令牌和不属于它的原生 owner 连接。
func (o ownerAccess) Environment(runtimeID string, environment []string) []string {
	environment = slices.DeleteFunc(slices.Clone(environment), func(entry string) bool {
		return strings.HasPrefix(entry, "FUSION_RUNNER_TOKEN=")
	})
	environment = append(environment, "FUSION_RUNNER_TOKEN=")

	if runtimeID == "claude" && o.PersonalCLI {
		environment = append(environment, "FUSION_CLAUDE_OWNER_SOCKET=")
		if o.NativeCommands[runtimeID] != "" {
			environment = append(environment, "CLAUDE_CODE_EXECUTABLE="+o.NativeCommands[runtimeID])
		}
	}
	return environment
}

// Attach 打开或续接当前 execution 的原生 owner；失败保留原恢复错误，调用方继续拥有收尾责任。
func (o ownerAccess) Attach(ctx context.Context, binding runnerv1.SessionBinding, resume bool, environment []string) (ownerAttachment, error) {
	result := ownerAttachment{Environment: environment}
	if !o.Enabled(binding.AgentRuntime) {
		return result, nil
	}
	var err error
	switch binding.AgentRuntime {
	case "codex":
		var attach sessiongateway.CodexAttach
		if resume {
			attach, err = o.Gateway.ReuseCodex(binding.TaskID, binding.WorkNodeID, binding.Attempt, o.Bridge)
		} else {
			attach, err = o.Gateway.PrepareCodex(ctx, binding.TaskID, binding.WorkNodeID, binding.Attempt, sessiongateway.CodexConfig{NativeCommand: o.NativeCommands[binding.AgentRuntime], BridgeCommand: o.Bridge, Environment: environment, WorkDir: binding.WorkDir})
		}
		result.ProviderSocket, result.TerminalSocket = attach.ProviderSocket, attach.TerminalSocket
		result.Environment = append(environment, "CODEX_PATH="+attach.BridgeCommand, "FUSION_CODEX_SOCKET="+attach.OwnerSocket)
	case "claude":
		var attach sessiongateway.ClaudeAttach
		if resume {
			attach, err = o.Gateway.ReuseClaude(binding.TaskID, binding.WorkNodeID, binding.Attempt, o.Bridge)
		} else {
			attach, err = o.Gateway.PrepareClaude(ctx, binding.TaskID, binding.WorkNodeID, binding.Attempt, sessiongateway.ClaudeConfig{NativeCommand: o.NativeCommands[binding.AgentRuntime], BridgeCommand: o.Bridge, Environment: environment, WorkDir: binding.WorkDir})
		}
		result.ProviderSocket = attach.ProviderSocket
		result.Environment = append(environment, "CLAUDE_CODE_EXECUTABLE="+attach.BridgeCommand, "FUSION_CLAUDE_OWNER_SOCKET="+attach.OwnerSocket)
	}
	if err == nil {
		return result, nil
	}
	if resume {
		// 保留既有合同：errors.Is 只暴露续跑拒绝，原 Provider 错误作为诊断文字。
		return result, fmt.Errorf("%w: %s", agentdriver.ErrSessionContinuationUnavailable, err.Error())
	}
	label := "Claude"
	if binding.AgentRuntime == "codex" {
		label = "Codex"
	}
	return result, fmt.Errorf("prepare Runner-owned %s session: %w", label, err)
}
