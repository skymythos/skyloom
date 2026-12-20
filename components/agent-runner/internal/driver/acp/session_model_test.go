package acpdriver

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	agentdriver "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/driver"
	dagrun "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/model"
	acp "github.com/coder/acp-go-sdk"
)

func TestSessionModelRejectsCredentialDriftAndUnavailableCLIModels(t *testing.T) {
	initial := dagrun.ModelSelection{GatewayID: "g", GatewayRevision: 1, CredentialRevision: 2, Profile: "coding", ProviderID: "openai", Protocol: "openai-responses", ModelID: "first"}
	var config acp.NewSessionResponse
	if err := json.Unmarshal([]byte(`{"sessionId":"s","configOptions":[{"id":"model","type":"select","category":"model","currentValue":"first","options":[{"value":"first"},{"value":"second"}]}]}`), &config); err != nil {
		t.Fatal(err)
	}
	session := &activeSession{id: "s", initial: initial, configuration: config, queued: make(chan sessionMessage, 4)}
	driver := &Driver{sessions: map[string]*activeSession{sessionKey("task", "code"): session}}
	selected := initial
	selected.ModelID = "second"
	selected.Profile = "review"
	for _, mutate := range []func(*dagrun.ModelSelection){
		func(m *dagrun.ModelSelection) { m.GatewayID = "other" },
		func(m *dagrun.ModelSelection) { m.GatewayRevision++ },
		func(m *dagrun.ModelSelection) { m.CredentialRevision++ },
		func(m *dagrun.ModelSelection) { m.Protocol = "anthropic-messages" },
		func(m *dagrun.ModelSelection) { m.ProviderID = "other" },
		func(m *dagrun.ModelSelection) { m.ModelID = "missing" },
		func(m *dagrun.ModelSelection) { m.Source = "local_cli" },
	} {
		invalid := selected
		mutate(&invalid)
		if err := driver.SendWithModel(t.Context(), "task", "code", "s", "next", invalid, true); !errors.Is(err, agentdriver.ErrSessionModelUnavailable) {
			t.Fatalf("expected rejection before cancel, got %v", err)
		}
	}
	if err := driver.SendWithModel(t.Context(), "task", "code", "stale", "next", selected, false); !errors.Is(err, agentdriver.ErrSessionChanged) {
		t.Fatal(err)
	}
	if len(session.queued) != 0 {
		t.Fatal("invalid selection enqueued a prompt")
	}
	if err := driver.SendWithModel(t.Context(), "task", "code", "s", "next", selected, false); err != nil {
		t.Fatal(err)
	}
	if queued := <-session.queued; queued.model.ModelID != "second" || queued.text != "next" {
		t.Fatalf("unexpected queued selection: %#v", queued)
	}
}

func TestQueuedModelsApplyAtTurnBoundaryAndPreserveUsageIdentity(t *testing.T) {
	root := t.TempDir()
	work := filepath.Join(root, "work")
	output := filepath.Join(root, "attempt", "outputs")
	for _, dir := range []string{work, output} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	initial := dagrun.ModelSelection{GatewayID: "gateway", GatewayRevision: 1, CredentialRevision: 2, Profile: "profile", ProviderID: "openai", ModelID: "gpt-test"}
	next := initial
	next.ModelID = "gpt-other"
	next.Profile = "review"
	var driver *Driver
	var mu sync.Mutex
	var turns, usage []string
	var err error
	driver, err = New(Config{Adapters: map[string]Adapter{"codex": {RuntimeID: "codex", Version: "test", Command: []string{os.Args[0], "-test.run=TestACPHelperProcess", "--"}}}, Model: model.Resolved{GatewayID: "gateway", GatewayRevision: 1, CredentialRevision: 2, Model: "profile", ProviderID: "openai", ModelID: "gpt-test", BaseURL: "https://gateway.invalid/v1", Secret: "secret"}, Environment: []string{"GO_WANT_ACP_HELPER=1", "GO_ACP_MODEL_CONFIG=1"}, Emit: func(event dagrun.Event) {
		if event.Type == "session.started" {
			for _, selection := range []dagrun.ModelSelection{next, initial} {
				if err := driver.SendWithModel(context.Background(), "task", "code", event.SessionID, "follow up", selection, false); err != nil {
					t.Error(err)
				}
			}
		}
		mu.Lock()
		defer mu.Unlock()
		if event.Type == "session.turn.started" {
			turns = append(turns, event.ModelID)
		}
		if event.Type == "session.usage" {
			usage = append(usage, event.ModelID)
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	request := dagrun.StageRequest{TaskID: "task", Attempt: 1, Stage: dagrun.Stage{ID: "code", AgentRuntime: dagrun.AgentRuntimeSelection{RuntimeID: "codex", AdapterVersion: "test", ProtocolVersion: 1}}, Model: initial, WorkDir: work, RuntimeDir: root, AttemptDir: filepath.Join(root, "attempt"), OutputDir: output}
	if err := driver.Execute(t.Context(), request); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	want := []string{"gpt-test", "gpt-other", "gpt-test"}
	if !reflect.DeepEqual(turns, want) || !reflect.DeepEqual(usage, want) {
		t.Fatalf("turn and billing identities: %v / %v", turns, usage)
	}
	if request.Model.ModelID != "gpt-test" {
		t.Fatal("initial request changed")
	}
}
