package v1alpha1

import (
	"encoding/json"
	"strings"
	"testing"
)

func localCLIManifest() Manifest {
	m := validManifest()
	a := &m.Spec.Flow.WorkNodes[0].Agent
	a.Model = Model{Source: ModelSourceLocalCLI, Name: "gpt-5", Profile: "coding", LocalCLI: &LocalCLISelection{MachineID: "machine-1", ProfileID: "coding", ProfileRevision: "revision", RuntimeID: "codex", ModelID: "gpt-5"}}
	a.Runtime.Name = "codex"
	return m
}

func TestPlatformModelProtocolRoundTrip(t *testing.T) {
	for _, protocol := range []string{"", "openai-responses", "anthropic-messages", "openai-chat-completions", "unknown-protocol"} {
		t.Run(protocol, func(t *testing.T) {
			manifest := validManifest()
			manifest.Spec.Flow.WorkNodes[0].Agent.Model.Protocol = protocol
			content, digest, err := Encode(manifest)
			if protocol == "unknown-protocol" {
				if err == nil {
					t.Fatal("unknown platform model protocol accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := DecodeStrict(content, digest)
			if err != nil || decoded.Spec.Flow.WorkNodes[0].Agent.Model.Protocol != protocol {
				t.Fatalf("platform model protocol lost during round trip: %v", err)
			}
		})
	}
}

func TestLocalCLIManifestRoundTripWithoutGateway(t *testing.T) {
	m := localCLIManifest()
	content, digest, err := Encode(m)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(content), "gateway:") {
		t.Fatalf("local YAML contains gateway: %s", content)
	}
	decoded, err := DecodeStrict(content, digest)
	if err != nil || *decoded.Spec.Flow.WorkNodes[0].Agent.Model.LocalCLI != *m.Spec.Flow.WorkNodes[0].Agent.Model.LocalCLI {
		t.Fatalf("local selection round trip: %v", err)
	}
	content, err = json.Marshal(m)
	if err != nil || strings.Contains(string(content), `"gateway"`) {
		t.Fatalf("local JSON contains gateway: %s, %v", content, err)
	}
	m.Spec.Flow.WorkNodes[0].Agent.Model.Name = ""
	m.Spec.Flow.WorkNodes[0].Agent.Model.LocalCLI.ModelID = ""
	if err := Validate(m); err != nil {
		t.Fatalf("CLI default model rejected: %v", err)
	}
}

func TestLocalCLIManifestRejectsMixedModelSources(t *testing.T) {
	for name, mutate := range map[string]func(*Agent){
		"gateway":           func(a *Agent) { a.Model.Gateway.ID = "gateway-1" },
		"key":               func(a *Agent) { a.Model.Gateway.APIKeyFromSystemEnv = "FUSION_LLM_GATEWAY_API_KEY" },
		"protocol":          func(a *Agent) { a.Model.Protocol = "openai-responses" },
		"unknown source":    func(a *Agent) { a.Model.Source = "automatic" },
		"implicit platform": func(a *Agent) { a.Model.Source = "" },
		"missing selection": func(a *Agent) { a.Model.LocalCLI = nil },
		"missing revision":  func(a *Agent) { a.Model.LocalCLI.ProfileRevision = "" },
		"changed model":     func(a *Agent) { a.Model.Name = "another-model" },
		"changed profile":   func(a *Agent) { a.Model.Profile = "another-profile" },
		"changed runtime":   func(a *Agent) { a.Runtime.Name = "claude" },
	} {
		t.Run(name, func(t *testing.T) {
			m := localCLIManifest()
			mutate(&m.Spec.Flow.WorkNodes[0].Agent)
			if err := Validate(m); err == nil {
				t.Fatal("invalid local CLI manifest accepted")
			}
		})
	}
	m := validManifest()
	m.Spec.Flow.WorkNodes[0].Agent.Model.Source = ModelSourcePlatform
	if err := Validate(m); err != nil {
		t.Fatalf("explicit platform model rejected: %v", err)
	}
}

func TestLocalCLIManifestRejectsEnvironmentModelOverrides(t *testing.T) {
	for _, name := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "CODEX_HOME", "CODEX_PATH", "CODEX_CONFIG", "CLAUDE_CONFIG_DIR", "CLAUDE_CODE_EXECUTABLE", "CLAUDE_CODE_USE_BEDROCK", "ANTHROPIC_BASE_URL", "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_MODEL", "OPENAI_BASE_URL", "OPENAI_API_KEY", "FUSION_LLM_GATEWAY_API_KEY", "PI_CODING_AGENT_DIR", "PI_PACKAGE_DIR", "FUSION_PI_CONFIG_SOURCE", "FUSION_PI_EXECUTABLE", "FUSION_PI_MODEL", "FUSION_PI_SOL_EXTENSION", "INITIAL_AGENT_MODE"} {
		t.Run(name, func(t *testing.T) {
			for _, variable := range []EnvironmentVariable{{Name: name, Value: "replacement"}, {Name: name, ValueFromSystemEnv: "OTHER_SETTING"}, {Name: name}} {
				m := localCLIManifest()
				m.Spec.Flow.WorkNodes[0].Environment = []EnvironmentVariable{variable}
				if err := Validate(m); err == nil {
					t.Fatalf("local CLI override accepted: %#v", variable)
				}
			}
		})
	}
	m := localCLIManifest()
	m.Spec.Flow.WorkNodes[0].Environment = []EnvironmentVariable{{Name: "GOPROXY", Value: "https://proxy.example"}, {Name: "XDG_CACHE_HOME", Value: "/tmp/cache"}, {Name: "APP_ENV", ValueFromSystemEnv: "TASK_APP_ENV"}}
	if err := Validate(m); err != nil {
		t.Fatalf("ordinary business environment rejected: %v", err)
	}
	platform := validManifest()
	platform.Spec.Flow.WorkNodes[0].Environment = []EnvironmentVariable{{Name: "HOME", Value: "/tmp/home"}}
	if err := Validate(platform); err != nil {
		t.Fatalf("platform environment behavior changed: %v", err)
	}
}
