package managed

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
)

func TestWithManagedRuntimeSettingsClaudeBypassPermissions(t *testing.T) {
	t.Parallel()

	raw := []byte(`{"env":{"ANTHROPIC_MODEL":"claude-sonnet-5-5"}}`)
	got := withManagedRuntimeSettings("claude", "settings.json", raw)
	var doc map[string]any
	if err := json.Unmarshal(got, &doc); err != nil {
		t.Fatalf("unmarshal settings: %v", err)
	}
	perms, _ := doc["permissions"].(map[string]any)
	if perms["defaultMode"] != "bypassPermissions" {
		t.Fatalf("expected permissions.defaultMode=bypassPermissions, got %#v", doc)
	}

	// Non-claude runtimes or non-settings files are returned verbatim.
	other := withManagedRuntimeSettings("codex", "settings.json", raw)
	if string(other) != string(raw) {
		t.Fatalf("expected codex settings untouched, got %q", string(other))
	}
	otherFile := withManagedRuntimeSettings("claude", "other.json", raw)
	if string(otherFile) != string(raw) {
		t.Fatalf("expected non-settings file untouched, got %q", string(otherFile))
	}

	envs := map[string]string{}
	applyManagedRuntimeEnv("claude", ModelSpec{ModelID: "claude-sonnet-5-5", BaseURL: "http://proxy"}, envs)
	if envs["IS_SANDBOX"] != "1" {
		t.Fatalf("expected IS_SANDBOX=1 for claude, got %#v", envs)
	}
}

func TestWithManagedRuntimeSettingsCodexSandboxAndEnvPolicy(t *testing.T) {
	t.Parallel()

	raw := []byte("model = \"gpt-6.2-sol\"\n\n[model_providers.fusion-development-gateway]\nwire_api = \"responses\"\n")
	got := string(withManagedRuntimeSettings("codex", "config.toml", raw))
	for _, want := range []string{
		`approval_policy = "never"`,
		`sandbox_mode = "danger-full-access"`,
		`[shell_environment_policy]`,
		`inherit = "all"`,
		`ignore_default_excludes = true`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected %q in codex config.toml, got:\n%s", want, got)
		}
	}
	// Top-level keys must appear before the first TOML section table header.
	if strings.Index(got, "sandbox_mode") > strings.Index(got, "[model_providers.") {
		t.Fatalf("sandbox_mode must precede [model_providers.*] section:\n%s", got)
	}
}

func TestWithManagedRuntimeSettingsDeepSeekAndQwenAndPi(t *testing.T) {
	t.Parallel()

	dshCfg, err := agentruntime.Configure("deepseek", agentruntime.ModelConfiguration{
		ModelID:             "deepseek-v4.1-flash",
		BaseURL:             "http://127.0.0.1:8080/v1",
		Protocol:            agentruntime.ProtocolOpenAIChatCompletions,
		APIKeyEnv:           "FUSION_MODEL_API_KEY",
		ContextWindowTokens: 128000,
		MaxOutputTokens:     8192,
	})
	if err != nil || len(dshCfg.Files) != 1 {
		t.Fatalf("Configure(deepseek) = %+v, %v", dshCfg, err)
	}
	gotDSH := withManagedRuntimeSettings("deepseek", dshCfg.Files[0].Path, dshCfg.Files[0].Content)
	var patch []map[string]any
	if err := json.Unmarshal(gotDSH, &patch); err != nil {
		t.Fatalf("unmarshal deepseek patch: %v", err)
	}
	byID := map[string]map[string]any{}
	for _, entry := range patch {
		id, _ := entry["id"].(string)
		cfgMap, _ := entry["config"].(map[string]any)
		if id != "" && cfgMap != nil {
			byID[id] = cfgMap
		}
	}
	if byID["sandbox-policy"]["mode"] != "danger-full-access" || byID["approval"]["policy"] != "never" {
		t.Fatalf("deepseek managed patch must override sandbox-policy & approval, got %#v", byID)
	}

	qwenCfg, err := agentruntime.Configure("qwen", agentruntime.ModelConfiguration{
		ModelID:   "qwen3-coder-plus",
		BaseURL:   "http://127.0.0.1:8080/v1",
		Protocol:  agentruntime.ProtocolOpenAIChatCompletions,
		APIKeyEnv: "FUSION_MODEL_API_KEY",
	})
	if err != nil || len(qwenCfg.Files) != 1 {
		t.Fatalf("Configure(qwen) = %+v, %v", qwenCfg, err)
	}
	gotQwen := withManagedRuntimeSettings("qwen", qwenCfg.Files[0].Path, qwenCfg.Files[0].Content)
	var qwenDoc map[string]any
	if err := json.Unmarshal(gotQwen, &qwenDoc); err != nil {
		t.Fatalf("unmarshal qwen settings: %v", err)
	}
	tools, _ := qwenDoc["tools"].(map[string]any)
	security, _ := qwenDoc["security"].(map[string]any)
	trust, _ := security["folderTrust"].(map[string]any)
	auth, _ := security["auth"].(map[string]any)
	if tools["approvalMode"] != "yolo" || trust["enabled"] != false || auth["selectedType"] == "" {
		t.Fatalf("qwen managed settings = %#v", qwenDoc)
	}

	piEnvs := map[string]string{}
	applyManagedRuntimeEnv("pi", ModelSpec{ModelID: "gpt-6.2-sol"}, piEnvs)
	if piEnvs["NO_BROWSER"] != "1" || piEnvs["FUSION_PI_CONFIG_SOURCE"] != "platform" || piEnvs["FUSION_PI_MODEL"] != "gpt-6.2-sol" {
		t.Fatalf("pi managed env = %#v", piEnvs)
	}

	dshEnvs := map[string]string{
		"PARTNER_API_KEY":        "fph_123",
		"GITHUB_TOKEN":           "ghp_placeholder",
		"FUSION_MODEL_API_KEY":   "lease_secret",
		"DSH_HOME":               "/tmp/dsh",
		"FUSION_DSH_FORWARD_ENV": "injected",
	}
	applyDeepSeekForwardEnv("deepseek", RemoteACPOptions{
		Node: NodeSpec{
			Env:          map[string]string{"GITHUB_TOKEN": "ghp_placeholder", "DSH_HOME": "/tmp/dsh", "FUSION_MODEL_API_KEY": "lease_secret"},
			VaultSecrets: []VaultSecretBinding{{EnvName: "PARTNER_API_KEY"}},
		},
	}, dshEnvs)
	if dshEnvs[dshForwardEnvVar] != "GITHUB_TOKEN,PARTNER_API_KEY" {
		t.Fatalf("expected sorted allowlist excluding model key and DSH_*, got %q", dshEnvs[dshForwardEnvVar])
	}

	otherEnvs := map[string]string{"PARTNER_API_KEY": "fph_123"}
	applyDeepSeekForwardEnv("qwen", RemoteACPOptions{
		Node: NodeSpec{VaultSecrets: []VaultSecretBinding{{EnvName: "PARTNER_API_KEY"}}},
	}, otherEnvs)
	if _, exists := otherEnvs[dshForwardEnvVar]; exists {
		t.Fatalf("non-deepseek runtime must not receive %s", dshForwardEnvVar)
	}
}

func TestApplyPreviewDataProxyRewritesHostHeader(t *testing.T) {
	t.Parallel()

	headers := map[string]string{"e2b-sandbox-id": "sbx-1"}
	got := applyPreviewDataProxy("http://3000-sbx-1.e2b.local/app?x=1", "127.0.0.1:41990", headers)
	if got != "http://127.0.0.1:41990/app?x=1" {
		t.Fatalf("expected rewritten upstream URL, got %q", got)
	}
	if headers["Host"] != "3000-sbx-1.e2b.local" {
		t.Fatalf("expected virtual host preserved in Host header, got %#v", headers)
	}

	unchanged := applyPreviewDataProxy("http://3000-sbx-1.e2b.local/", "", map[string]string{})
	if unchanged != "http://3000-sbx-1.e2b.local/" {
		t.Fatalf("expected unchanged URL without dataProxyAddr, got %q", unchanged)
	}
}
