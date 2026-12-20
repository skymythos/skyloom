package cowork

import (
	"fmt"
	"net/url"
	"strings"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
)

// AttemptGate 使用控制面内网地址；包下载地址可能是 CDN，不能用它推断授权入口。
func AttemptGate(lookup func(string) (string, bool)) (*agentsservice.AttemptGate, error) {
	key, _ := lookup(DownloadTokenKeyEnv)
	target, _ := lookup("FUSION_AUTOMATION_AUTHORIZATION_URL")
	target = strings.TrimSpace(target)
	if target == "" {
		base, err := downloadBaseURL(func(name string) (string, bool) {
			if name == downloadBaseURLEnv {
				return "", false
			}
			return lookup(name)
		})
		if err != nil {
			return nil, err
		}
		target = strings.TrimSuffix(base, "/internal/capabilities") + "/internal/automation/authorize"
	}
	if !validAuthorizationURL(target) {
		return nil, fmt.Errorf("invalid FUSION_AUTOMATION_AUTHORIZATION_URL")
	}
	return &agentsservice.AttemptGate{Key: []byte(key), URL: target}, nil
}

func validAuthorizationURL(target string) bool {
	parsed, err := url.Parse(target)
	return err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Host != "" && parsed.User == nil && parsed.RawQuery == "" && parsed.Fragment == ""
}
