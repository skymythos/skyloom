package dshconfig

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/piconfig"
)

func testModel() piconfig.Model {
	return piconfig.Model{Route: piconfig.Route{ModelID: "deepseek-v4.1-flash"}, BaseURL: "http://127.0.0.1:1234/v1", Protocol: piconfig.ProtocolOpenAIChatCompletions, APIKeyEnvironment: "FUSION_LLM_GATEWAY_API_KEY", ContextWindowTokens: 128000, MaxOutputTokens: 4096}
}

func TestBuildPinsGatewayAndConservativePolicy(t *testing.T) {
	for _, protocol := range []string{piconfig.ProtocolOpenAIChatCompletions, piconfig.ProtocolOpenAIResponses, piconfig.ProtocolAnthropicMessages} {
		t.Run(protocol, func(t *testing.T) {
			model := testModel()
			model.Protocol = protocol
			data, err := Build(model)
			if err != nil {
				t.Fatal(err)
			}
			var patch []struct {
				ID       string         `json:"id"`
				Config   map[string]any `json:"config"`
				Disabled bool           `json:"disabled"`
			}
			if err := json.Unmarshal(data, &patch); err != nil {
				t.Fatal(err)
			}
			byID := make(map[string]map[string]any)
			for _, entry := range patch {
				byID[entry.ID] = entry.Config
				if entry.Config == nil && !entry.Disabled {
					t.Fatalf("ambient provider/settings entry enabled: %s", entry.ID)
				}
			}
			if byID["acp"]["model"] != model.ModelID || byID["acp"]["provider"] != ProviderID || byID["sandbox-policy"]["mode"] != "read-only" || byID["approval"]["policy"] != "ask" {
				t.Fatalf("incorrect routing/policy: %s", data)
			}
			if !strings.Contains(string(data), model.APIKeyEnvironment) || !strings.Contains(string(data), model.BaseURL) || !strings.Contains(string(data), `"contextWindow": 128000`) {
				t.Fatalf("frozen endpoint/credential/capacity missing: %s", data)
			}
		})
	}
}

func TestBuildUsesProtocolEffortsForUnregisteredModels(t *testing.T) {
	for _, protocol := range []string{piconfig.ProtocolAnthropicMessages, piconfig.ProtocolOpenAIResponses, piconfig.ProtocolOpenAIChatCompletions} {
		model := testModel()
		model.ModelID, model.Protocol = "unregistered-model", protocol
		data, err := Build(model)
		if err != nil {
			t.Fatal(err)
		}
		var patch []struct {
			ID     string `json:"id"`
			Config struct {
				Providers map[string]struct {
					Reasoning string `json:"reasoning"`
					Models    []struct {
						Efforts map[string]string `json:"reasoningEfforts"`
					} `json:"models"`
				} `json:"providers"`
			} `json:"config"`
		}
		if err := json.Unmarshal(data, &patch); err != nil {
			t.Fatal(err)
		}
		for _, entry := range patch {
			if entry.ID != "llm-pi-ai" {
				continue
			}
			provider := entry.Config.Providers[ProviderID]
			if provider.Reasoning != "default" {
				t.Fatal("server default was replaced", provider.Reasoning)
			}
			efforts := provider.Models[0].Efforts
			want := []string{"default", "off", "minimal", "low", "medium", "high", "xhigh", "max"}
			if protocol == piconfig.ProtocolAnthropicMessages {
				want = []string{"default", "off", "low", "medium", "high", "xhigh", "max"}
			}
			if len(efforts) != len(want) {
				t.Fatal("incorrect protocol options", efforts)
			}
			for _, level := range want {
				wire := level
				if level == "off" {
					wire = "none"
				}
				if efforts[level] != wire {
					t.Fatalf("%s was rewritten: %v", level, efforts)
				}
			}
		}
	}
}

func TestBuildRejectsInvalidFrozenConfiguration(t *testing.T) {
	for name, mutate := range map[string]func(*piconfig.Model){
		"protocol":            func(m *piconfig.Model) { m.Protocol = "unknown" },
		"credential URL":      func(m *piconfig.Model) { m.BaseURL = "https://user:password@example.com" },
		"query URL":           func(m *piconfig.Model) { m.BaseURL += "?key=secret" },
		"credential variable": func(m *piconfig.Model) { m.APIKeyEnvironment = "KEY;bad" },
		"empty model":         func(m *piconfig.Model) { m.ModelID = "" },
		"line break":          func(m *piconfig.Model) { m.ModelID = "model\nother" },
		"unknown context":     func(m *piconfig.Model) { m.ContextWindowTokens = 0 },
		"unknown output":      func(m *piconfig.Model) { m.MaxOutputTokens = 0 },
		"overflow":            func(m *piconfig.Model) { m.MaxOutputTokens = ^uint64(0) },
	} {
		t.Run(name, func(t *testing.T) {
			model := testModel()
			mutate(&model)
			if _, err := Build(model); err == nil {
				t.Fatal("invalid configuration accepted")
			}
		})
	}
}

func TestWritePreservesSessionsAndRejectsSymlinkHome(t *testing.T) {
	home := t.TempDir()
	marker := filepath.Join(home, "persisted-session")
	if err := os.WriteFile(marker, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := Write(home, testModel()); err != nil {
			t.Fatal(err)
		}
	}
	info, err := os.Stat(filepath.Join(home, PatchFile))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("private patch: %v, %v", info, err)
	}
	if content, err := os.ReadFile(marker); err != nil || string(content) != "keep" {
		t.Fatalf("persisted session changed: %q, %v", content, err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(home, link); err != nil {
		t.Fatal(err)
	}
	if err := Write(link, testModel()); err == nil {
		t.Fatal("symlink home accepted")
	}
	if err := Write("relative", testModel()); err == nil {
		t.Fatal("relative home accepted")
	}
}

func TestOpaqueModelValueKeepsProviderIdentity(t *testing.T) {
	id := `model/"quoted"`
	if got, ok := ModelID(ModelValue(id)); !ok || got != id {
		t.Fatalf("model value round trip = %q, %v", got, ok)
	}
	for _, value := range []string{`model`, `["other","model"]`, `["fusion-development-gateway",""]`, `["fusion-development-gateway","model","extra"]`} {
		if _, ok := ModelID(value); ok {
			t.Fatalf("invalid route accepted: %s", value)
		}
	}
}

func TestBuildPreservesExplicitNonReasoningAndInputCapabilities(t *testing.T) {
	model := testModel()
	model.ModelID = "unknown-model"
	model.Reasoning = new(false)
	model.Inputs = []string{"text", "image"}
	data, err := Build(model)
	if err != nil || !strings.Contains(string(data), `"reasoningEfforts": false`) || !strings.Contains(string(data), `"image"`) {
		t.Fatalf("explicit capabilities lost: %s, %v", data, err)
	}
	model.Inputs = []string{"audio"}
	if _, err := Build(model); err == nil {
		t.Fatal("undeclared input modality accepted")
	}
}
