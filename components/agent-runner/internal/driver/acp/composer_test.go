package acpdriver

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	driver "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/driver"
	dag "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/model"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/smartapproval"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
	acp "github.com/coder/acp-go-sdk"
)

type composerAgent struct {
	acp.Agent
	mu                      sync.Mutex
	values                  map[string][2]string
	prompts                 []acp.PromptRequest
	loads                   []acp.LoadSessionRequest
	canceled                []acp.SessionId
	newErr, setErr, loadErr error
	ignoreModel             bool
}

func composerOptions(model, effort string) []acp.SessionConfigOption {
	var options []acp.SessionConfigOption
	body := `[{"id":"model","category":"model","type":"select","name":"Model","currentValue":"MODEL","options":[{"value":"first","name":"First"},{"value":"second","name":"Second"}]},{"id":"effort","category":"thought_level","type":"select","name":"Reasoning effort","currentValue":"EFFORT","options":[{"value":"low","name":"Low"},{"value":"high","name":"High"}]}]`
	_ = json.Unmarshal([]byte(strings.ReplaceAll(strings.ReplaceAll(body, "MODEL", model), "EFFORT", effort)), &options)
	return options
}
func (a *composerAgent) NewSession(_ context.Context, _ acp.NewSessionRequest) (acp.NewSessionResponse, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.newErr != nil {
		return acp.NewSessionResponse{}, a.newErr
	}
	id := "probe"
	a.values[id] = [2]string{"first", "low"}
	return acp.NewSessionResponse{SessionId: acp.SessionId(id), ConfigOptions: composerOptions("first", "low")}, nil
}
func (a *composerAgent) SetSessionConfigOption(_ context.Context, q acp.SetSessionConfigOptionRequest) (acp.SetSessionConfigOptionResponse, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.setErr != nil {
		return acp.SetSessionConfigOptionResponse{}, a.setErr
	}
	v := q.ValueId
	pair := a.values[string(v.SessionId)]
	switch v.ConfigId {
	case "model":
		if !a.ignoreModel {
			pair[0] = string(v.Value)
		}
	case "effort":
		pair[1] = string(v.Value)
	default:
		return acp.SetSessionConfigOptionResponse{}, errors.New("unsupported")
	}
	a.values[string(v.SessionId)] = pair
	return acp.SetSessionConfigOptionResponse{ConfigOptions: composerOptions(pair[0], pair[1])}, nil
}
func (a *composerAgent) Cancel(_ context.Context, q acp.CancelNotification) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.canceled = append(a.canceled, q.SessionId)
	return nil
}
func (a *composerAgent) LoadSession(_ context.Context, q acp.LoadSessionRequest) (acp.LoadSessionResponse, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.loads = append(a.loads, q)
	if a.loadErr != nil {
		return acp.LoadSessionResponse{}, a.loadErr
	}
	pair := a.values[string(q.SessionId)]
	return acp.LoadSessionResponse{ConfigOptions: composerOptions(pair[0], pair[1])}, nil
}
func (a *composerAgent) Prompt(_ context.Context, q acp.PromptRequest) (acp.PromptResponse, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.prompts = append(a.prompts, q)
	return acp.PromptResponse{StopReason: acp.StopReasonEndTurn}, nil
}
func composerConnection(t *testing.T) (*Driver, *activeSession, *composerAgent) {
	t.Helper()
	agent := &composerAgent{values: map[string][2]string{"main": {"first", "low"}}}
	clientRead, agentWrite := io.Pipe()
	agentRead, clientWrite := io.Pipe()
	acp.NewAgentSideConnection(agent, agentWrite, agentRead)
	client := acp.NewClientSideConnection(&runnerClient{}, clientWrite, clientRead)
	t.Cleanup(func() { _ = clientWrite.Close(); _ = agentWrite.Close(); _ = clientRead.Close(); _ = agentRead.Close() })
	initial := dag.ModelSelection{GatewayID: "g", GatewayRevision: 1, CredentialRevision: 1, ProviderID: "openai", ModelID: "first", Profile: "coding"}
	session := &activeSession{id: "main", initial: initial, currentModel: initial, client: client, cwd: t.TempDir(), attempt: 1, runtimeID: "codex", replaying: &atomic.Bool{}, configuration: acp.NewSessionResponse{SessionId: "main", ConfigOptions: composerOptions("first", "low")}, queued: make(chan sessionMessage, 4), turns: &turnGate{}, capabilities: acp.AgentCapabilities{LoadSession: true, McpCapabilities: acp.McpCapabilities{Http: true}}}
	return &Driver{sessions: map[string]*activeSession{sessionKey("task", "code"): session}}, session, agent
}
func TestTaskConfigurationProbeNeverPromptsOrMutatesPrimarySession(t *testing.T) {
	d, s, a := composerConnection(t)
	model := s.initial
	model.ModelID = "second"
	cfg, err := d.ReadConfiguration(t.Context(), "task", "code", "main", model)
	if err != nil || cfg.Thinking == nil || cfg.Thinking.DefaultValue != "low" {
		t.Fatal(cfg, err)
	}
	if _, err = d.ReadConfiguration(t.Context(), "task", "code", "stale", model); !errors.Is(err, driver.ErrSessionChanged) {
		t.Fatal("stale session accepted:", err)
	}
	if _, err = d.ReadConfiguration(t.Context(), "task", "code", "main", model); err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.prompts) != 0 || a.values["main"] != [2]string{"first", "low"} || a.values["probe"][0] != "second" {
		t.Fatal("probe mutated main session or called Prompt")
	}
}
func TestManagedMessageAppliesFrozenThinkingAndMCPAtOriginalSessionBoundary(t *testing.T) {
	d, s, a := composerConnection(t)
	selected := s.initial
	selected.Composer = &native.ComposerSelection{Thinking: &native.ThinkingSelection{ConfigID: "effort", Value: "high"}}
	runtime := native.ComposerRuntime{Instructions: "skill rules", MCPServers: []native.MCPServer{{Name: "selected", URL: "https://mcp.example", Headers: []native.HTTPHeader{{Name: "Authorization", Value: "private-token"}}}}}
	request := dag.StageRequest{TaskID: "task", Attempt: 1, Stage: dag.Stage{ID: "code"}, Model: selected, ComposerRuntime: runtime}
	prepared, err := d.prepareComposerPrompt(t.Context(), s, request, "original text")
	if err != nil {
		t.Fatal(err)
	}
	reason, err := d.promptTurn(t.Context(), s.client, s.turns, s.id, request, Adapter{}, prepared, nil)
	if err != nil || reason != "end_turn" {
		t.Fatal(reason, err)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.prompts) != 1 || a.prompts[0].SessionId != "main" || !strings.Contains(a.prompts[0].Prompt[0].Text.Text, "skill rules") || a.values["main"][1] != "high" || len(a.loads) != 1 || a.loads[0].SessionId != "main" {
		t.Fatal("frozen inputs or original session were lost")
	}
}
func TestComposerPermissionUsesScopedOnceApprovalAndFailsClosed(t *testing.T) {
	var input acp.RequestPermissionRequest
	_ = json.Unmarshal([]byte(`{"sessionId":"s","toolCall":{"toolCallId":"write","title":"write owner-secret","kind":"edit"},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"},{"optionId":"always","name":"Always","kind":"allow_always"},{"optionId":"deny","name":"Deny","kind":"reject_once"}]}`), &input)
	d := &Driver{}
	for _, mode := range []string{"confirm_each", "smart_approval", "automatic"} {
		t.Run(mode, func(t *testing.T) {
			asked := 0
			request := dag.StageRequest{Model: dag.ModelSelection{Composer: &native.ComposerSelection{ActionMode: mode}}, AskQuestion: func(_ context.Context, _, title string, schema json.RawMessage) (uq.Question, error) {
				asked++
				if strings.Contains(string(schema), "always") {
					t.Fatal("persistent approval exposed")
				}
				return uq.Question{State: uq.StateAnswered, Answers: json.RawMessage(`{"decision":"allow"}`)}, nil
			}}
			result, err := d.composerPermission(t.Context(), request, input)
			raw, _ := json.Marshal(result)
			if err != nil || !strings.Contains(string(raw), `"allow"`) {
				t.Fatal(result, err)
			}
			if asked != map[bool]int{true: 0, false: 1}[mode == "automatic"] {
				t.Fatal("approval mode ignored")
			}
		})
	}
	request := dag.StageRequest{Model: dag.ModelSelection{Composer: &native.ComposerSelection{WorkMode: "plan", ActionMode: "automatic"}}}
	result, err := d.composerPermission(t.Context(), request, input)
	raw, _ := json.Marshal(result)
	if err != nil || !strings.Contains(string(raw), "cancelled") {
		t.Fatal("plan allowed write", result, err)
	}
	request.Model.Composer.WorkMode = "default"
	request.Model.Composer.ActionMode = "confirm_each"
	if result, err = d.composerPermission(t.Context(), request, input); err != nil {
		t.Fatal(err)
	}
	raw, _ = json.Marshal(result)
	if !strings.Contains(string(raw), "cancelled") {
		t.Fatal("missing approval did not fail closed")
	}
}

func TestComposerPermissionSmartApprovalClassifier(t *testing.T) {
	var verdict atomic.Value
	verdict.Store(`{"risk":"low","decision":"allow","reason":"安全修改"}`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"output_text":` + strconvQuote(verdict.Load().(string)) + `}`))
	}))
	defer server.Close()

	d := &Driver{
		reviewer: smartapproval.NewReviewer(),
		config: Config{
			Model: model.Resolved{Protocol: "openai-responses", BaseURL: server.URL, Secret: "k", ModelID: "m"},
		},
	}
	var input acp.RequestPermissionRequest
	_ = json.Unmarshal([]byte(`{"sessionId":"s","toolCall":{"toolCallId":"edit-1","title":"edit main.go","kind":"edit","rawInput":{"path":"main.go"}},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"},{"optionId":"deny","name":"Deny","kind":"reject_once"}]}`), &input)

	asked := 0
	request := dag.StageRequest{
		WorkDir:          "/workspace",
		ComposerUserText: "update main.go",
		Model:            dag.ModelSelection{Composer: &native.ComposerSelection{ActionMode: "smart_approval"}},
		AskQuestion: func(_ context.Context, _, title string, _ json.RawMessage) (uq.Question, error) {
			asked++
			if !strings.Contains(title, "高危操作") {
				t.Fatalf("missing reason in question title: %q", title)
			}
			return uq.Question{State: uq.StateAnswered, Answers: json.RawMessage(`{"decision":"allow"}`)}, nil
		},
	}
	res, err := d.composerPermission(t.Context(), request, input)
	raw, _ := json.Marshal(res)
	if err != nil || asked != 0 || !strings.Contains(string(raw), `"allow"`) {
		t.Fatalf("expected auto-allow without question, got res=%s asked=%d err=%v", raw, asked, err)
	}

	verdict.Store(`{"risk":"high","decision":"ask","reason":"高危操作"}`)
	res, err = d.composerPermission(t.Context(), request, input)
	raw, _ = json.Marshal(res)
	if err != nil || asked != 1 || !strings.Contains(string(raw), `"allow"`) {
		t.Fatalf("expected human approval on high risk, got res=%s asked=%d err=%v", raw, asked, err)
	}
}

func TestPermissionTitleIncludesCommandSummaryAndRedactsSecret(t *testing.T) {
	var input acp.RequestPermissionRequest
	_ = json.Unmarshal([]byte(`{"sessionId":"s","toolCall":{"toolCallId":"cmd-1","title":"bash","kind":"execute","rawInput":{"command":"echo secret-123 && ls -la"}},"options":[]}`), &input)
	got := permissionTitle(input, "secret-123")
	if !strings.HasPrefix(got, "bash: echo [REDACTED] && ls -la") {
		t.Fatalf("unexpected composer permission title: %q", got)
	}
	var noTitle acp.RequestPermissionRequest
	_ = json.Unmarshal([]byte(`{"sessionId":"s","toolCall":{"toolCallId":"cmd-2","kind":"execute","rawInput":{"command":"pwd"}},"options":[]}`), &noTitle)
	if got := permissionTitle(noTitle, ""); got != "原生工具操作: pwd" {
		t.Fatalf("unexpected fallback composer permission title: %q", got)
	}
	var codexEdit acp.RequestPermissionRequest
	_ = json.Unmarshal([]byte(`{"sessionId":"s","toolCall":{"toolCallId":"edit-2","title":"Editing files","kind":"edit","locations":[{"path":"src/app.ts"}]},"options":[]}`), &codexEdit)
	if got := permissionTitle(codexEdit, ""); got != "Editing files: src/app.ts" {
		t.Fatalf("unexpected codex edit composer permission title: %q", got)
	}
}

func strconvQuote(value string) string {
	encoded, _ := json.Marshal(value)
	return string(encoded)
}
