package application

import (
	"fmt"
	"strings"
)

// ValidateSandboxProviders 在启动副作用前拒绝退役或未知的 Provider 配置。
// Task Flow 与 Automations 已统一收口到标准 e2b；Development（SkyBot）继续使用内置 agent-sandbox。
func (opts Options) ValidateSandboxProviders() error {
	_, _, err := resolveSandboxProviderModes(opts)
	return err
}

func resolveSandboxProviderModes(opts Options) (task, development string, err error) {
	task = strings.TrimSpace(opts.TaskSandboxProvider)
	switch task {
	case "", "e2b":
		task = "e2b"
	case "agent-sandbox":
		return "", "", fmt.Errorf("--task-sandbox-provider=agent-sandbox is retired: Task Flow and Automations exclusively use --task-sandbox-provider=e2b (standard E2B / OpenKruise Agents)")
	case "kubernetes":
		return "", "", fmt.Errorf("--task-sandbox-provider=kubernetes is retired: Task Flow and Automations exclusively use --task-sandbox-provider=e2b")
	case "external":
		return "", "", fmt.Errorf("--task-sandbox-provider=external is retired: migrate to --task-sandbox-provider=e2b (standard E2B / OpenKruise Agents)")
	default:
		return "", "", fmt.Errorf("unsupported --task-sandbox-provider=%q", task)
	}

	development = strings.TrimSpace(opts.DevelopmentSandboxProvider)
	switch development {
	case "", "agent-sandbox":
		development = "agent-sandbox"
	case "e2b":
		development = "e2b"
	case "kubernetes":
		return "", "", fmt.Errorf("--development-sandbox-provider=kubernetes is retired: migrate to --development-sandbox-provider=e2b or the built-in agent-sandbox CRD/controller (--development-sandbox-provider=agent-sandbox)")
	case "external":
		return "", "", fmt.Errorf("--development-sandbox-provider=external is retired: SkyBot development sandboxes support --development-sandbox-provider=e2b or agent-sandbox")
	default:
		return "", "", fmt.Errorf("unsupported --development-sandbox-provider=%q", development)
	}
	return task, development, nil
}
