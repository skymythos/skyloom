package managed

import (
	"maps"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

func stageGitCLIEnv(_ *GitSpec, _ string, _ *NodeMaterializationSpec, _ map[string]string) {
}

func buildUnitGateEnv(_ RunRecord, node NodeSpec) map[string]string {
	envs := make(map[string]string, len(node.Env)+1)
	maps.Copy(envs, node.Env)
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
