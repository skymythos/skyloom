package agentbotv1

import (
	"maps"
	"net/url"
	"strings"
)

var managedGitCLIEnvVars = map[string]struct{}{
	"GH_TOKEN":                {},
	"GH_ENTERPRISE_TOKEN":     {},
	"GH_HOST":                 {},
	"GH_PROMPT_DISABLED":      {},
	"GH_NO_UPDATE_NOTIFIER":   {},
	"GITHUB_TOKEN":            {},
	"GITHUB_ENTERPRISE_TOKEN": {},
	"GITLAB_TOKEN":            {},
	"GITLAB_HOST":             {},
	"GITLAB_API_HOST":         {},
	"GITLAB_URI":              {},
}

// IsManagedGitCLIEnvVar reports whether name is a gh/glab credential or host
// environment variable managed by Fusion and stripped from inherited process envs.
func IsManagedGitCLIEnvVar(name string) bool {
	upper := strings.ToUpper(strings.TrimSpace(name))
	if upper == "" {
		return false
	}
	if strings.HasPrefix(upper, "GLAB_") {
		return true
	}
	_, ok := managedGitCLIEnvVars[upper]
	return ok
}

// GitCLIEnvForTarget builds non-interactive gh or glab process environment variables
// scoped to a single Git Connector target and raw token without persisting files on disk.
func GitCLIEnvForTarget(provider, baseURL, apiBaseURL, token string) map[string]string {
	tok := strings.TrimSpace(token)
	if tok == "" || strings.ContainsAny(tok, "\x00\r\n") {
		return nil
	}
	base, ok := parseGitCLIBaseURL(baseURL)
	if !ok {
		return nil
	}
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "github":
		if strings.Trim(base.EscapedPath(), "/") != "" {
			return nil
		}
		return buildGitHubCLIEnv(base, tok)
	case "gitlab":
		return buildGitLabCLIEnv(base, apiBaseURL, tok)
	default:
		return nil
	}
}

// GitCLIEnvFromCredentials derives unambiguous gh/glab process environment variables
// from user-authorized Git credentials while failing closed on ambiguous same-tier hosts.
func GitCLIEnvFromCredentials(credentials []GitCredential) map[string]string {
	publicGH, enterpriseGH, gitlab := partitionGitCredentials(credentials)
	out := make(map[string]string)
	applyGitHubBuckets(out, publicGH, enterpriseGH)
	if len(gitlab) == 1 {
		maps.Copy(out, GitCLIEnvForTarget("gitlab", gitlab[0].ScopeURL, gitlab[0].APIBaseURL, gitlab[0].Token))
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func partitionGitCredentials(credentials []GitCredential) (publicGH, enterpriseGH, gitlab []GitCredential) {
	for _, cred := range credentials {
		tok := strings.TrimSpace(cred.Token)
		if tok == "" || strings.ContainsAny(tok, "\x00\r\n") {
			continue
		}
		base, ok := parseGitCLIBaseURL(cred.ScopeURL)
		if !ok {
			continue
		}
		switch inferGitCLIProvider(cred, base) {
		case "github":
			if strings.Trim(base.EscapedPath(), "/") != "" {
				continue
			}
			if strings.EqualFold(base.Host, "github.com") {
				publicGH = append(publicGH, cred)
			} else {
				enterpriseGH = append(enterpriseGH, cred)
			}
		case "gitlab":
			gitlab = append(gitlab, cred)
		}
	}
	return publicGH, enterpriseGH, gitlab
}

func applyGitHubBuckets(out map[string]string, publicGH, enterpriseGH []GitCredential) {
	hasPublic := len(publicGH) == 1
	hasEnterprise := len(enterpriseGH) == 1
	if hasPublic {
		maps.Copy(out, GitCLIEnvForTarget("github", publicGH[0].ScopeURL, publicGH[0].APIBaseURL, publicGH[0].Token))
	}
	if hasEnterprise {
		maps.Copy(out, GitCLIEnvForTarget("github", enterpriseGH[0].ScopeURL, enterpriseGH[0].APIBaseURL, enterpriseGH[0].Token))
	}
	if hasPublic && hasEnterprise {
		delete(out, "GH_HOST")
	}
}

func buildGitHubCLIEnv(base *url.URL, token string) map[string]string {
	host := strings.ToLower(base.Host)
	env := map[string]string{
		"GH_HOST":               host,
		"GH_PROMPT_DISABLED":    "1",
		"GH_NO_UPDATE_NOTIFIER": "1",
	}
	if host == "github.com" {
		env["GH_TOKEN"] = token
	} else {
		env["GH_ENTERPRISE_TOKEN"] = token
	}
	return env
}

func buildGitLabCLIEnv(base *url.URL, apiBaseURL, token string) map[string]string {
	env := map[string]string{
		"GITLAB_HOST":       formatGitLabHost(base),
		"GITLAB_TOKEN":      token,
		"GLAB_CHECK_UPDATE": "false",
		"NO_PROMPT":         "1",
	}
	if api, ok := parseGitCLIBaseURL(apiBaseURL); ok && !strings.EqualFold(api.Host, base.Host) {
		env["GITLAB_API_HOST"] = strings.ToLower(api.Host)
	}
	return env
}

func formatGitLabHost(base *url.URL) string {
	host := strings.ToLower(base.Scheme) + "://" + strings.ToLower(base.Host)
	trimmedPath := strings.TrimRight(base.EscapedPath(), "/")
	if trimmedPath != "" {
		host += trimmedPath
	}
	return host
}

func inferGitCLIProvider(cred GitCredential, base *url.URL) string {
	switch strings.ToLower(strings.TrimSpace(cred.Provider)) {
	case "github":
		return "github"
	case "gitlab":
		return "gitlab"
	case "":
		if strings.EqualFold(base.Host, "github.com") {
			return "github"
		}
		if strings.EqualFold(base.Host, "gitlab.com") {
			return "gitlab"
		}
		return ""
	default:
		return ""
	}
}

func parseGitCLIBaseURL(raw string) (*url.URL, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, false
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, false
	}
	if strings.ToLower(u.Scheme) != "https" || strings.TrimSpace(u.Hostname()) == "" {
		return nil, false
	}
	return u, true
}
