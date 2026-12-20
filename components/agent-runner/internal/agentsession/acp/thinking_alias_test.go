package acpbot

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"

	harness "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness/acp"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	acp "github.com/coder/acp-go-sdk"
)

func TestSelectThinkingRejectsUnlistedValuesDespiteLegacyAliases(t *testing.T) {
	option := parseThinkingAliasOption(t, `{"id":"thinking_level","name":"Thinking","category":"thought_level","type":"select","currentValue":"high","options":[{"value":"low","name":"Low"},{"value":"high","name":"High"}],"_meta":{"fusion.io/pi-thinking-aliases":{"xhigh":"high","medium":"high"}}}`)
	rt := &Session{runtimeID: "pi", configuration: harness.Configuration{Options: []acp.SessionConfigOption{{Select: option}}}}
	for _, value := range []string{"xhigh", "medium", "invented"} {
		selection := &native.ThinkingSelection{ConfigID: "thinking_level", Value: value}
		if err := rt.SelectThinking(t.Context(), selection); err == nil {
			t.Fatalf("unlisted effort %q was accepted", value)
		}
		if selection.Value != value {
			t.Fatal("selection was rewritten")
		}
	}
}

func TestThinkingConfigurationDoesNotExposeACPPrivateMetadata(t *testing.T) {
	option := parseThinkingAliasOption(t, `{"id":"thinking_level","name":"Thinking","category":"thought_level","type":"select","currentValue":"high","options":[{"value":"low","name":"Low"},{"value":"high","name":"High"}],"_meta":{"fusion.io/pi-thinking-aliases":{"xhigh":"high"}}}`)
	configuration := harness.ThinkingConfiguration([]acp.SessionConfigOption{{Select: option}}, nil)
	encoded, err := json.Marshal(configuration)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "fusion.io/pi-thinking-aliases") || strings.Contains(string(encoded), "xhigh") {
		t.Fatalf("ACP-private alias leaked into public configuration: %s", encoded)
	}
}

func TestSelectThinkingPreservesExactEffortThroughACPPort(t *testing.T) {
	option := parseThinkingAliasOption(t, `{"id":"thinking_level","name":"Thinking","category":"thought_level","type":"select","currentValue":"low","options":[{"value":"off","name":"Off"},{"value":"low","name":"Low"},{"value":"high","name":"High"},{"value":"max","name":"Max"},{"value":"xhigh","name":"Xhigh"}],"_meta":{"fusion.io/pi-thinking-aliases":{"xhigh":"high"}}}`)
	updated := parseThinkingAliasOption(t, `{"id":"thinking_level","name":"Thinking","category":"thought_level","type":"select","currentValue":"xhigh","options":[{"value":"off","name":"Off"},{"value":"low","name":"Low"},{"value":"high","name":"High"},{"value":"max","name":"Max"},{"value":"xhigh","name":"Xhigh"}],"_meta":{"fusion.io/pi-thinking-aliases":{"xhigh":"high"}}}`)
	clientRead, agentWrite := io.Pipe()
	agentRead, clientWrite := io.Pipe()
	agent := &thinkingPortAgent{selected: make(chan acp.SetSessionConfigOptionRequest, 1), options: []acp.SessionConfigOption{{Select: updated}}}
	acp.NewAgentSideConnection(agent, agentWrite, agentRead)
	client := acp.NewClientSideConnection(&thinkingPortClient{}, clientWrite, clientRead)
	t.Cleanup(func() {
		_ = clientWrite.Close()
		_ = agentWrite.Close()
		_ = clientRead.Close()
		_ = agentRead.Close()
	})
	rt := &Session{runtimeID: "pi", id: "session-1", client: client, configuration: harness.Configuration{Options: []acp.SessionConfigOption{{Select: option}}}}
	selection := &native.ThinkingSelection{ConfigID: "thinking_level", Value: "xhigh"}
	if err := rt.SelectThinking(t.Context(), selection); err != nil {
		t.Fatal(err)
	}
	request := <-agent.selected
	if request.ValueId == nil || request.ValueId.ConfigId != option.Id || request.ValueId.Value != "xhigh" {
		t.Fatalf("ACP received rewritten thinking selection: %+v", request.ValueId)
	}
	if selection.Value != "xhigh" {
		t.Fatalf("selectThinking mutated caller selection: %+v", selection)
	}
	if got := harness.ThinkingOption(rt.configuration.Options).CurrentValue; got != "xhigh" {
		t.Fatalf("runtime config did not retain exact current value: %q", got)
	}
}

type thinkingPortAgent struct {
	acp.Agent
	selected chan acp.SetSessionConfigOptionRequest
	options  []acp.SessionConfigOption
}

func (a *thinkingPortAgent) SetSessionConfigOption(_ context.Context, request acp.SetSessionConfigOptionRequest) (acp.SetSessionConfigOptionResponse, error) {
	a.selected <- request
	return acp.SetSessionConfigOptionResponse{ConfigOptions: a.options}, nil
}

type thinkingPortClient struct{ acp.Client }

func parseThinkingAliasOption(t *testing.T, data string) *acp.SessionConfigOptionSelect {
	t.Helper()
	var option acp.SessionConfigOptionSelect
	if err := json.Unmarshal([]byte(data), &option); err != nil {
		t.Fatal(err)
	}
	return &option
}
