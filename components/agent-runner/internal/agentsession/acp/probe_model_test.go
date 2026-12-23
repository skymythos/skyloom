package acpbot

import (
	"encoding/json"
	"io"
	"testing"

	harness "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness/acp"
	acp "github.com/coder/acp-go-sdk"
)

func testIgnoredModelSession(t *testing.T) *Session {
	ar, cw := io.Pipe()
	cr, aw := io.Pipe()
	t.Cleanup(func() { _ = ar.Close(); _ = aw.Close(); _ = cr.Close(); _ = cw.Close() })
	agent := &thinkingPortAgent{selected: make(chan acp.SetSessionConfigOptionRequest, 2)}
	acp.NewAgentSideConnection(agent, aw, ar)
	return &Session{id: "probe", runtimeID: "codex", client: acp.NewClientSideConnection(&thinkingPortClient{}, cw, cr), configuration: harness.Configuration{}}
}

func TestConfigurationModelSelectionChecksOfferedAndAppliedValue(t *testing.T) {
	rt := testIgnoredModelSession(t)
	if err := rt.ProbeModel(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	var options []acp.SessionConfigOption
	if err := json.Unmarshal([]byte(`[{"id":"model","category":"model","type":"select","currentValue":"old","options":[{"value":"old","name":"Old"},{"value":"new","name":"New"}]}]`), &options); err != nil {
		t.Fatal(err)
	}
	rt.configuration.Mu.Lock()
	rt.configuration.Options = options
	rt.configuration.Mu.Unlock()
	if err := rt.ProbeModel(t.Context(), "old"); err != nil {
		t.Fatal(err)
	}
	if err := rt.ProbeModel(t.Context(), "invented"); err == nil {
		t.Fatal("unoffered model accepted")
	}
	if err := rt.ProbeModel(t.Context(), "new"); err == nil {
		t.Fatal("ignored model update accepted")
	}
}
