package application

import (
	"errors"
	"regexp"
	"strings"

	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

var sourceDriverName = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]*[a-z0-9]$`)

// workspaceSourceConfiguration 是平台部署配置，绝不从个人Runtime.Env读取。
// 空allowlist保留Agent，缺省不为任何存储或旧镜像签发来源证明。
func workspaceSourceConfiguration(lookup func(string) (string, bool)) (drivers, images []string, err error) {
	value, _ := lookup("FUSION_WORKSPACE_SOURCE_CSI_DRIVERS")
	drivers, err = sourceConfigurationList(value, func(name string) bool { return len(name) <= 253 && sourceDriverName.MatchString(name) })
	if err != nil {
		return nil, nil, errors.New("invalid workspace source CSI driver configuration")
	}
	value, _ = lookup("FUSION_WORKSPACE_SOURCE_RUNNER_IMAGES")
	images, err = sourceConfigurationList(value, sandbox.DigestPinnedImage)
	if err != nil {
		return nil, nil, errors.New("workspace source runner images must be digest pinned")
	}
	return drivers, images, nil
}

func sourceConfigurationList(raw string, valid func(string) bool) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var values []string
	seen := map[string]bool{}
	for field := range strings.SplitSeq(raw, ",") {
		value := strings.TrimSpace(field)
		if !valid(value) {
			return nil, errors.New("invalid workspace source configuration value")
		}
		if !seen[value] {
			seen[value] = true
			values = append(values, value)
		}
	}
	return values, nil
}
