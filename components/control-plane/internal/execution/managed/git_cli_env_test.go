package managed

import (
	"encoding/base64"
	"maps"
	"strings"
	"testing"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func TestStageGitCLIEnvAndUnitGateRedaction(t *testing.T) {
	t.Parallel()

	gheToken := "ghp_enterprise_secret_token_99"
	basicGHE := "Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+gheToken))
	gitSpec := &GitSpec{
		Provider:      "github",
		BaseURL:       "https://ghe.corp.internal",
		APIBaseURL:    "https://ghe.corp.internal/api/v3",
		RepositoryURL: "https://ghe.corp.internal/org/repo.git",
		AuthHeader:    basicGHE,
	}

	envs := map[string]string{}
	stageGitCLIEnv(gitSpec, "", &NodeMaterializationSpec{
		GitCredentials: []agentbotv1.GitCredential{
			{ScopeURL: "https://github.com", Username: "x-access-token", Token: "ghp_public_override", Provider: "github"},
		},
	}, envs)
	if envs["GH_HOST"] != "ghe.corp.internal" || envs["GH_ENTERPRISE_TOKEN"] != gheToken || envs["GH_TOKEN"] != "ghp_public_override" {
		t.Fatalf("unexpected staged git cli envs: %#v", envs)
	}

	rec := RunRecord{
		Spec: RunSpec{
			Git: &GitSpec{
				Provider:   "gitlab",
				BaseURL:    "https://code.corp.internal/gitlab",
				APIBaseURL: "https://api.code.corp.internal/api/v4",
				AuthHeader: "Basic " + base64.StdEncoding.EncodeToString([]byte("oauth2:glpat_secret_unit_gate_88")),
			},
		},
	}
	gateEnv := buildUnitGateEnv(rec, NodeSpec{Env: map[string]string{"FOO": "bar"}})
	want := map[string]string{
		"FOO":                 "bar",
		"GITLAB_HOST":         "https://code.corp.internal/gitlab",
		"GITLAB_API_HOST":     "api.code.corp.internal",
		"GITLAB_TOKEN":        "glpat_secret_unit_gate_88",
		"GLAB_CHECK_UPDATE":   "false",
		"NO_PROMPT":           "1",
		"GIT_TERMINAL_PROMPT": "0",
	}
	if !maps.Equal(gateEnv, want) {
		t.Fatalf("gateEnv = %#v, want %#v", gateEnv, want)
	}

	rawFailure := "glab ci status failed with header " + rec.Spec.Git.AuthHeader + " and token glpat_secret_unit_gate_88"
	redacted := redactUnitGateOutput(nil, rec.Spec.Git, NodeSpec{}, rawFailure)
	if strings.Contains(redacted, "glpat_secret_unit_gate_88") || strings.Contains(redacted, rec.Spec.Git.AuthHeader) || !strings.Contains(redacted, "[REDACTED]") {
		t.Fatalf("redacted output leaked secret: %q", redacted)
	}
}

func TestBuildUnitGateEnvEmptyWhenUnconfigured(t *testing.T) {
	t.Parallel()

	if got := buildUnitGateEnv(RunRecord{}, NodeSpec{}); got != nil {
		t.Fatalf("expected nil env when nothing is configured, got %#v", got)
	}
}
