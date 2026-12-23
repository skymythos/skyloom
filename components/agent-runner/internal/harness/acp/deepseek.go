package acpharness

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/dshconfig"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/piconfig"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/qwenconfig"
)

func isolatedHomeFromEnvironment(environment []string, resolved harness.Model, runtimeLabel string) (string, error) {
	home := ""
	for _, value := range environment {
		if value, found := strings.CutPrefix(value, "HOME="); found {
			home = value
		}
	}
	if !filepath.IsAbs(home) || resolved.LocalCLI {
		return "", errors.New(runtimeLabel + " requires an isolated platform Agent home")
	}
	return home, nil
}

func nativeConfigModel(resolved harness.Model) piconfig.Model {
	return piconfig.Model{
		Route:               piconfig.Route{ModelID: resolved.ModelID},
		BaseURL:             resolved.BaseURL,
		Protocol:            resolved.Protocol,
		APIKeyEnvironment:   runnerv1.RunnerModelAPIKeyEnv,
		ContextWindowTokens: resolved.ContextWindowTokens,
		MaxOutputTokens:     resolved.MaxOutputTokens,
		Inputs:              slices.Clone(resolved.InputModalities),
	}
}

// PrepareDeepSeekEnvironment 只使用执行器提供的隔离 HOME，防止读取 Worker 的 DSH 登录与设置。
func PrepareDeepSeekEnvironment(environment []string, resolved harness.Model) ([]string, error) {
	home, err := isolatedHomeFromEnvironment(environment, resolved, "DeepSeek Harness")
	if err != nil {
		return nil, err
	}
	dshHome := filepath.Join(home, ".dsh")
	if err := dshconfig.Write(dshHome, nativeConfigModel(resolved)); err != nil {
		return nil, err
	}
	environment = replaceEnvironment(environment, "DSH_HOME", dshHome)
	return replaceEnvironment(environment, "DSH_AGENTS_HOME", filepath.Join(home, ".agents")), nil
}

// PrepareQwenEnvironment 只使用执行器提供的隔离 HOME，防止继承 Worker 的 ~/.qwen 登录与配置。
func PrepareQwenEnvironment(environment []string, resolved harness.Model) ([]string, error) {
	home, err := isolatedHomeFromEnvironment(environment, resolved, "Qwen Code")
	if err != nil {
		return nil, err
	}
	qwenHome := filepath.Join(home, ".qwen")
	if err := qwenconfig.Write(qwenHome, nativeConfigModel(resolved)); err != nil {
		return nil, err
	}
	return replaceEnvironment(environment, "QWEN_HOME", qwenHome), nil
}

func replaceEnvironment(values []string, name, value string) []string {
	result := make([]string, 0, len(values)+1)
	for _, entry := range values {
		if !strings.HasPrefix(entry, name+"=") {
			result = append(result, entry)
		}
	}
	return append(result, name+"="+value)
}

// PrepareGatewayEnvironment 仅对需要独立配置的 Harness 写入路由；home 为空时沿用已绑定环境。
func PrepareGatewayEnvironment(runtimeID, home string, environment []string, resolved harness.Model) ([]string, error) {
	if runtimeID != "deepseek" && runtimeID != "qwen" {
		return environment, nil
	}
	if home != "" {
		environment = append(environment, "HOME="+home)
	}
	if runtimeID == "qwen" {
		return PrepareQwenEnvironment(environment, resolved)
	}
	return PrepareDeepSeekEnvironment(environment, resolved)
}
