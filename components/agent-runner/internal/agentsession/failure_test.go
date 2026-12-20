package agentsession

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
)

func TestSessionFailureWithStatusCodeRedactsSecretsAcrossTextAndData(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "fixture.py")
	source := strings.Replace(
		fixture,
		"elif 'typed-failure' in text:\n      result={'stopReason':'end_turn','_meta':{'jetbrains':{'air':{'version':1,'sessionFailure':{'id':'turn-error','revision':1,'phase':'active','category':'provider_error','source':'codex','safeMessage':'The model rejected a requested tool.','retryable':False}}}}}",
		"elif 'typed-502' in text:\n      result={'stopReason':'end_turn','_meta':{'jetbrains':{'air':{'version':1,'sessionFailure':{'id':'turn-502','revision':1,'phase':'active','category':'upstream_unavailable','source':'pi','safeMessage':'Model gateway returned HTTP 502 (transport_error) secret','retryable':True,'statusCode':502}}}}}",
		1,
	)
	if err := os.WriteFile(script, []byte(source), 0700); err != nil {
		t.Fatal(err)
	}
	manager, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"python3", script}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = manager.Close() })
	input := agentbotv1.RunRequest{
		WorkspaceID:       "ws-1",
		ConversationID:    "conv-1",
		TurnID:            "turn-502",
		RuntimeID:         "codex",
		RuntimeGeneration: 7,
		Model:             agentbotv1.Model{Protocol: "openai-responses", BaseURL: "http://gateway", APIKey: "secret", ModelID: "m"},
		Prompt:            "typed-502",
		ActionMode:        "confirm_each",
	}
	body := serveRunBody(t, manager.Handler(), input)
	if strings.Contains(body, `"secret"`) || strings.Contains(body, "502 (transport_error) secret") {
		t.Fatalf("event leaked secret: %s", body)
	}
	events := decodeSidecarEvents(t, []byte(body))
	last := events[len(events)-1]
	if last.Kind != "failed" || last.ErrorCode != "upstream_unavailable" || last.Text != "Model gateway returned HTTP 502 (transport_error) [REDACTED]" {
		t.Fatalf("unexpected failed event=%+v", last)
	}
	var payload struct {
		FailureStage      string `json:"failureStage"`
		FailureReason     string `json:"failureReason"`
		FailureStatusCode int    `json:"failureStatusCode"`
		FailureMessage    string `json:"failureMessage"`
	}
	if err := json.Unmarshal(last.Data, &payload); err != nil {
		t.Fatalf("unmarshal data: %v", err)
	}
	if payload.FailureStage != "model_request" || payload.FailureReason != "upstream_unavailable" || payload.FailureStatusCode != 502 || payload.FailureMessage != last.Text {
		t.Fatalf("unexpected data payload=%+v", payload)
	}
}

func TestClassifyPromptFailureMapsKnownCausesWithoutLeakingRawErrors(t *testing.T) {
	canceledCtx, cancel := context.WithCancel(t.Context())
	cancel()
	code, text := classifyPromptFailure(canceledCtx, errors.New("raw-secret"))
	if code != "cancelled" || text != "The native ACP turn was cancelled" {
		t.Fatalf("cancelled=%s %q", code, text)
	}

	cases := []struct {
		name     string
		err      error
		wantCode string
		wantText string
	}{
		{"nil", nil, "runtime_failed", "The native ACP turn did not complete"},
		{"permission", errors.New(`{"code":-32603,"message":"Internal error","data":{"details":"PI_PERMISSION_DENIED"}}`), "permission_denied", "Tool permission request was denied"},
		{"provider", errors.New(`{"code":-32603,"message":"Internal error","data":{"details":"PI_PROVIDER_FAILURE"}}`), "provider_error", "Model provider request failed"},
		{"events", errors.New("PI_EVENT_DELIVERY_FAILED"), "runtime_failed", "Agent runtime event delivery failed"},
		{"eof", io.EOF, "runtime_failed", "Agent runtime process exited before completing"},
		{"unexpected eof", io.ErrUnexpectedEOF, "runtime_failed", "Agent runtime process exited before completing"},
		{"unknown", errors.New("raw-secret-must-not-appear"), "runtime_failed", "The native ACP turn did not complete"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotCode, gotText := classifyPromptFailure(t.Context(), tc.err)
			if gotCode != tc.wantCode || gotText != tc.wantText || strings.Contains(gotText, "raw-secret") {
				t.Fatalf("got=(%q, %q), want=(%q, %q)", gotCode, gotText, tc.wantCode, tc.wantText)
			}
		})
	}
}

func TestPiFailedProtocolMismatchResetsSessionAndBoundaryChangeClearsOldProtocol(t *testing.T) {
	root := t.TempDir()
	script := filepath.Join(root, "fixture.py")
	source := strings.Replace(
		fixture,
		"elif method=='session/new': assert authenticated; open(os.path.join(os.getcwd(),'new-sessions'),'a').write('new\\n'); result={'sessionId':'native-1','configOptions':config_options(),'modes':{'currentModeId':'default','availableModes':[{'id':'default','name':'Default'},{'id':'plan','name':'Plan'}]}}\n  elif method=='session/load': result={'configOptions':config_options()}",
		"elif method=='session/new': assert authenticated; open(os.path.join(os.getcwd(),'lifecycle.log'),'a').write('new\\n'); sid='native-'+str(sum(1 for _ in open(os.path.join(os.getcwd(),'lifecycle.log')))); result={'sessionId':sid,'configOptions':config_options(),'modes':{'currentModeId':'default','availableModes':[{'id':'default','name':'Default'},{'id':'plan','name':'Plan'}]}}\n  elif method=='session/load': open(os.path.join(os.getcwd(),'lifecycle.log'),'a').write('load\\n'); result={'configOptions':config_options()}",
		1,
	)
	if err := os.WriteFile(script, []byte(source), 0700); err != nil {
		t.Fatal(err)
	}
	manager, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"pi": {"python3", script}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = manager.Close() })

	base := agentbotv1.RunRequest{
		WorkspaceID: "ws-1", ConversationID: "conv-fail", TurnID: "turn-1",
		RuntimeID: "pi", RuntimeGeneration: 7, ActionMode: "automatic",
		Model:  agentbotv1.Model{Protocol: "anthropic-messages", BaseURL: "http://gateway", APIKey: "secret", ModelID: "gpt-6.1-terra", Capabilities: modelv1.Capabilities{ContextWindowTokens: 128000, MaxOutputTokens: 8192}},
		Prompt: "typed-failure",
	}
	failedEvents := decodeSidecarEvents(t, []byte(serveRunBody(t, manager.Handler(), base)))
	if failedEvents[len(failedEvents)-1].Kind != "failed" {
		t.Fatalf("expected failed first turn: %+v", failedEvents)
	}

	base.TurnID = "turn-2"
	base.Model.Protocol = "openai-responses"
	base.Prompt = "recover"
	recoveredEvents := decodeSidecarEvents(t, []byte(serveRunBody(t, manager.Handler(), base)))
	if recoveredEvents[len(recoveredEvents)-1].Kind != "completed" {
		t.Fatalf("expected recovered turn: %+v", recoveredEvents)
	}
	lifecycle, err := os.ReadFile(filepath.Join(root, "sessions", "ws-1", "conv-fail", "lifecycle.log"))
	if err != nil || string(lifecycle) != "new\nnew\n" {
		t.Fatalf("expected fresh session/new after failed protocol mismatch, got %q err=%v", lifecycle, err)
	}

	base.TurnID = "turn-3"
	base.ContextBoundary = time.Now().UTC().Format(time.RFC3339Nano)
	base.Model.Protocol = "openai-chat-completions"
	boundaryEvents := decodeSidecarEvents(t, []byte(serveRunBody(t, manager.Handler(), base)))
	if boundaryEvents[len(boundaryEvents)-1].Kind != "completed" {
		t.Fatalf("expected completed turn after context boundary reset: %+v", boundaryEvents)
	}
	lifecycle, err = os.ReadFile(filepath.Join(root, "sessions", "ws-1", "conv-fail", "lifecycle.log"))
	if err != nil || string(lifecycle) != "new\nnew\nnew\n" {
		t.Fatalf("expected fresh session/new after context boundary reset, got %q err=%v", lifecycle, err)
	}
	manager.mu.Lock()
	conv := manager.state.Conversations[key("ws-1", "conv-fail")]
	manager.mu.Unlock()
	if conv == nil || conv.NativeSessionID != "native-3" || conv.ModelProtocol != "openai-chat-completions" {
		t.Fatalf("unexpected conversation state after resets: %+v", conv)
	}
}

func TestManagedPiConnectionFingerprintTracksModelAndCapacityChanges(t *testing.T) {
	t.Parallel()
	base := agentbotv1.Model{Protocol: "openai-responses", BaseURL: "http://gateway", APIKey: "secret", ModelID: "gpt-6.1-terra", Capabilities: modelv1.Capabilities{ContextWindowTokens: 128000, MaxOutputTokens: 8192}}
	native := newTestNative(t)
	baseFP := native.Fingerprint("pi", base, nil, nil)

	variants := []agentbotv1.Model{base, base, base, base}
	variants[0].Protocol = "openai-chat-completions"
	variants[1].ModelID = "gpt-6.2-sol"
	variants[2].ContextWindowTokens = 256000
	variants[3].MaxOutputTokens = 16384
	for index, variant := range variants {
		if native.Fingerprint("pi", variant, nil, nil) == baseFP {
			t.Fatalf("variant %d ignored fingerprint change: %+v", index, variant)
		}
	}
	local := agentbotv1.Model{Protocol: "local_cli", ModelID: "m1", Identity: `{"runtimeId":"pi","modelId":"m1"}`}
	localOther := local
	localOther.ModelID = "m2"
	if native.Fingerprint("pi", local, nil, nil) != native.Fingerprint("pi", localOther, nil, nil) {
		t.Fatal("local_cli fingerprint should rely on Identity")
	}
}
