package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	developmentenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
)

// UpgradeDevelopmentEnvironment 对一个用户的个人开发环境执行一个托管运行时升级阶段，并把结果以 JSON 打印到标准输出。
// 它只装配运行时层（配置、基础设施、身份、平台服务和执行域），并且不执行任何迁移。
// opts.UpgradeDevelopmentEnvironmentUser 是环境所有者，opts.UpgradeDevelopmentEnvironmentStage 是 plan、stop、apply 或 start。
func UpgradeDevelopmentEnvironment(opts Options) error {
	return upgradeDevelopmentEnvironment(opts, newInClusterAgentSandbox, os.Stdout)
}

// upgradeDevelopmentEnvironment 是 UpgradeDevelopmentEnvironment 的实现。newAgentSandbox 和 out 是测试注入点：
// 生产环境传入 newInClusterAgentSandbox 和标准输出，测试传入假工厂和缓冲区。
func upgradeDevelopmentEnvironment(opts Options, newAgentSandbox agentSandboxFactory, out io.Writer) error {
	life := newLifecycle()
	defer life.Close()
	taskMode, developmentMode, err := resolveSandboxProviderModes(opts)
	if err != nil {
		return err
	}
	rt, err := assembleRuntime(life, &opts, sandboxProviderModes{task: taskMode, development: developmentMode}, true, newAgentSandbox)
	if err != nil {
		return reportStartup(err)
	}
	return runDevelopmentEnvironmentUpgrade(life, rt.execution.developmentEnvironmentService, opts.UpgradeDevelopmentEnvironmentUser, opts.UpgradeDevelopmentEnvironmentStage, out)
}

// developmentEnvironmentUpgrader 是升级命令使用的开发环境操作。
type developmentEnvironmentUpgrader interface {
	PlanRuntimeUpgrade(ctx context.Context, principal identity.Principal, id string) (developmentenvironment.RuntimeUpgradePlan, error)
	Stop(ctx context.Context, principal identity.Principal, id string) (developmentenvironment.Environment, error)
	UpgradeRuntime(ctx context.Context, principal identity.Principal, id string) (developmentenvironment.Environment, error)
	Start(ctx context.Context, principal identity.Principal, id string) (developmentenvironment.Environment, error)
}

// runDevelopmentEnvironmentUpgrade 在两分钟期限内执行一个升级阶段，收到中断或 SIGTERM 时取消。
// 失败时记录日志并返回 StartupError(1)；成功时把结果编码为一行 JSON 写入 out。
func runDevelopmentEnvironmentUpgrade(life *lifecycle, service developmentEnvironmentUpgrader, owner, stage string, out io.Writer) error {
	principal := identity.Principal{SubjectID: strings.TrimSpace(owner)}
	operationSignalCtx, stopOperation := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	operationCtx, cancelOperation := context.WithTimeout(operationSignalCtx, 2*time.Minute)
	life.OnStop(stopOperation, cancelOperation)
	output, err := runDevelopmentEnvironmentStage(operationCtx, service, principal, strings.TrimSpace(stage))
	if err != nil {
		slog.Error("upgrade personal Development Environment runtime", "error", err)
		return StartupError(1)
	}
	encoded, encodeErr := json.Marshal(output)
	if encodeErr != nil {
		slog.Error("encode Development Environment upgrade result", "error", encodeErr)
		return StartupError(1)
	}
	_, _ = fmt.Fprintln(out, string(encoded))
	return nil
}

func runDevelopmentEnvironmentStage(ctx context.Context, service developmentEnvironmentUpgrader, principal identity.Principal, stage string) (any, error) {
	switch stage {
	case "plan":
		return service.PlanRuntimeUpgrade(ctx, principal, "")
	case "stop":
		return service.Stop(ctx, principal, "")
	case "apply":
		return service.UpgradeRuntime(ctx, principal, "")
	case "start":
		return service.Start(ctx, principal, "")
	default:
		return nil, errors.New("upgrade-development-environment-stage must be plan, stop, apply, or start")
	}
}
