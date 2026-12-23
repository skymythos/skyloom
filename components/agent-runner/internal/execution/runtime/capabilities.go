package taskruntime

import (
	"fmt"
	"os/exec"
	"runtime"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"

	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

// ValidateExecutionCapabilities 将平台声明与当前 Runner 的平台、工具链和命令安装状态比较。
// 检查命令可执行不等于已验证云端版本或摘要；快照仍保留 declared 证据等级。
func (config ACPConfig) ValidateExecutionCapabilities(snapshot *executionmanifest.ExecutionCapabilitySnapshot) error {
	if snapshot == nil {
		return nil
	}
	if err := snapshot.Validate(); err != nil {
		return err
	}
	if snapshot.TargetKind != executionmanifest.ExecutionTargetSandbox || snapshot.Platform != runtime.GOOS+"/"+runtime.GOARCH {
		return fmt.Errorf("execution capability target or platform does not match sandbox Runner")
	}
	if config.Toolchain.SchemaVersion != "" {
		if err := config.Toolchain.Validate(); err != nil {
			return err
		}
		if snapshot.Platform != config.Toolchain.Platform {
			return fmt.Errorf("execution capability platform differs from frozen toolchain")
		}
	}

	for _, id := range append([]string{snapshot.Profile.RuntimeID}, snapshot.Profile.SupportedRuntimeIDs...) {
		if _, ok := agentruntime.Lookup(id); !ok {
			return fmt.Errorf("execution capability runtime %q is not registered", id)
		}
		argv := config.Commands[id]
		commands := []string{""}
		if len(argv) > 0 {
			commands[0] = argv[0]
		}
		definition, _ := agentruntime.Get(id)
		if definition.LocalCLI {
			commands = append(commands, config.NativeCommands[id])
		}
		for _, command := range commands {
			if _, err := exec.LookPath(command); err != nil {
				return fmt.Errorf("execution capability runtime %q executable unavailable: %w", id, err)
			}
		}
	}
	return nil
}
