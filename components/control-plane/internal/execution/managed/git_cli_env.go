package managed

import (
	"encoding/base64"
	"maps"
	"net/url"
	"strings"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

func stageGitCLIEnv(git *GitSpec, fallbackAuthHeader string, mat *NodeMaterializationSpec, envs map[string]string) {
	if envs == nil {
		return
	}
	if mat != nil && len(mat.GitCredentials) > 0 {
		maps.Copy(envs, agentbotv1.GitCLIEnvFromCredentials(mat.GitCredentials))
	}
	if git == nil {
		return
	}
	authHeader := firstNonEmpty(git.AuthHeader, fallbackAuthHeader)
	rawToken := extractGitRawToken(authHeader)
	if rawToken == "" {
		return
	}
	maps.Copy(envs, agentbotv1.GitCLIEnvForTarget(git.Provider, gitSpecBaseURL(git), git.APIBaseURL, rawToken))
}

func buildUnitGateEnv(rec RunRecord, node NodeSpec) map[string]string {
	envs := make(map[string]string, len(node.Env)+6)
	maps.Copy(envs, node.Env)
	stageGitCLIEnv(rec.Spec.Git, "", node.Materialize, envs)
	if len(envs) == 0 {
		return nil
	}
	envs["GIT_TERMINAL_PROMPT"] = "0"
	return envs
}

func redactUnitGateOutput(sanitize transcriptstore.SanitizerFunc, git *GitSpec, node NodeSpec, raw string) string {
	text := sanitizeNodeOutputText(sanitize, raw)
	if text == "" {
		return ""
	}
	gitAuth := ""
	if git != nil {
		gitAuth = git.AuthHeader
	}
	secrets := collectRunSecrets(node.Model.APIKey, gitAuth, node.Materialize)
	for _, sec := range secrets {
		text = strings.ReplaceAll(text, sec, "[REDACTED]")
	}
	if len(text) > maxGateErrorTailBytes {
		text = text[len(text)-maxGateErrorTailBytes:]
	}
	return text
}

func extractGitRawToken(authHeader string) string {
	trimmed := strings.TrimSpace(authHeader)
	scheme, credential, ok := strings.Cut(trimmed, " ")
	if !ok {
		return ""
	}
	switch strings.ToLower(strings.TrimSpace(scheme)) {
	case "bearer":
		return strings.TrimSpace(credential)
	case "basic":
		decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(credential))
		if err != nil {
			return ""
		}
		_, password, found := strings.Cut(string(decoded), ":")
		if !found {
			return ""
		}
		return strings.TrimSpace(password)
	default:
		return ""
	}
}

func gitSpecBaseURL(git *GitSpec) string {
	if git == nil {
		return ""
	}
	if base := strings.TrimSpace(git.BaseURL); base != "" {
		return base
	}
	parsed, err := url.Parse(strings.TrimSpace(git.RepositoryURL))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return ""
	}
	return parsed.Scheme + "://" + parsed.Host
}
