package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentbridge"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/spf13/cobra"
)

type exitStatus struct{ code int }

func (status exitStatus) Error() string {
	return fmt.Sprintf("Agent process exited with code %d", status.code)
}

// NewCommand 构造无状态 bridge 命令；上游 CLI 参数必须逐字透传，不能由 Cobra 解析。
func NewCommand() *cobra.Command {
	return &cobra.Command{
		Use:                "fusion-agent-bridge [upstream arguments]",
		Short:              "Bridge Agent executable stdio to the Runner",
		DisableFlagParsing: true,
		SilenceErrors:      true,
		SilenceUsage:       true,
		RunE: func(cmd *cobra.Command, args []string) error {
			code, err := run(cmd.Context(), args, cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr())
			if err != nil {
				return err
			}
			if code != 0 {
				return exitStatus{code: code}
			}
			return nil
		},
	}
}

// Execute 运行 bridge，并保留上游进程退出码；桥接失败打印原有前缀并返回 1。
func Execute(ctx context.Context, args []string, input io.Reader, output, errorOutput io.Writer) int {
	cmd := NewCommand()
	cmd.SetArgs(args)
	cmd.SetIn(input)
	cmd.SetOut(output)
	cmd.SetErr(errorOutput)
	if err := cmd.ExecuteContext(ctx); err != nil {
		var status exitStatus
		if errors.As(err, &status) {
			return status.code
		}
		_, _ = fmt.Fprintln(errorOutput, "fusion-agent-bridge:", err)
		return 1
	}
	return 0
}

func run(ctx context.Context, args []string, input io.Reader, output, errorOutput io.Writer) (int, error) {
	if ownerSocket := strings.TrimSpace(os.Getenv("FUSION_CLAUDE_OWNER_SOCKET")); ownerSocket != "" {
		return runClaudeOwner(ctx, ownerSocket, args, input, output, errorOutput)
	}
	binding, bindingErr := bindingFromEnvironment()
	if bindingErr == nil && strings.HasPrefix(binding.AgentRuntime, "claude@") {
		cwd, _ := os.Getwd()
		return agentbridge.BridgeClaudeStream(ctx, binding.ProviderSocket, "observer", binding.NativeSessionID, cwd, args, input, output, errorOutput)
	}
	if !contains(args, "app-server") {
		return 1, errors.New("unsupported Agent executable contract")
	}
	socketPath := strings.TrimSpace(os.Getenv("FUSION_CODEX_SOCKET"))
	if socketPath == "" {
		if bindingErr != nil {
			return 1, bindingErr
		}
		if !strings.HasPrefix(binding.AgentRuntime, "codex@") || binding.Ownership != "runner" {
			return 1, errors.New("session binding is not a Runner-owned Codex session")
		}
		socketPath = binding.ProviderSocket
	}
	if err := agentbridge.BridgeNDJSONWebSocket(ctx, socketPath, input, output); err != nil {
		return 1, err
	}
	return 0, nil
}

func bindingFromEnvironment() (runnerv1.SessionBinding, error) {
	bindingPath := strings.TrimSpace(os.Getenv("FUSION_SESSION_BINDING"))
	encoded, err := os.ReadFile(bindingPath)
	if err != nil {
		return runnerv1.SessionBinding{}, fmt.Errorf("read session binding: %w", err)
	}
	var binding runnerv1.SessionBinding
	if err := json.Unmarshal(encoded, &binding); err != nil {
		return binding, fmt.Errorf("decode session binding: %w", err)
	}
	if binding.Ownership != "runner" || binding.ProviderSocket == "" {
		return binding, errors.New("session binding is not attachable")
	}
	return binding, nil
}

func contains(arguments []string, expected string) bool {
	for _, argument := range arguments {
		if argument == expected {
			return true
		}
	}
	return false
}
