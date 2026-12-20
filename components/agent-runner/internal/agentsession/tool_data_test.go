package agentsession

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	acp "github.com/coder/acp-go-sdk"
)

func toolWire(t *testing.T, secrets []string, updates ...string) []native.Event {
	t.Helper()
	var events []native.Event
	active := &activeTurn{secrets: secrets, emit: func(event native.Event) error { events = append(events, event); return nil }}
	client := &client{runtime: &runtime{runtimeID: "pi", current: active}}
	for _, update := range updates {
		var notification acp.SessionNotification
		if err := json.Unmarshal([]byte(`{"sessionId":"s","update":`+update+`}`), &notification); err != nil {
			t.Fatal(err)
		}
		if err := client.SessionUpdate(t.Context(), notification); err != nil {
			t.Fatal(err)
		}
	}
	return events
}

func toolDetail(t *testing.T, event native.Event) map[string]any {
	t.Helper()
	var data map[string]any
	if err := json.Unmarshal(event.Data, &data); err != nil {
		t.Fatal(err)
	}
	return data
}

func TestToolWireRawFailureSnapshots(t *testing.T) {
	for _, example := range []struct{ tool, kind, input, failure string }{
		{"read", "read", `{"path":"control-plane/internal/server/supply_routes.go"}`, "ENOENT: no such file or directory"},
		{"bash", "execute", `{"command":"rustup toolchain list","timeout":60}`, "info: downloading component 'cargo'\nCommand timed out after 60 seconds"},
		{"bash", "execute", `{"command":"python3 -B control-plane/tools/check_open_source.py"}`, "Open-source checks failed:\n- expected an English subject and body\nCommand exited with code 1"},
		{"bash", "execute", `{"command":"go test ./internal/pkg/..."}`, "directory prefix internal/pkg does not contain main module or its selected dependencies"},
		{"bash", "execute", `{"command":"cd control-plane; timeout 90s go test ./internal/pkg/..."}`, "go: downloading github.com/google/uuid v1.6.0\nCommand exited with code 124"},
	} {
		t.Run(example.failure, func(t *testing.T) {
			output, _ := json.Marshal(map[string]any{"content": []any{map[string]any{"type": "text", "text": example.failure}}})
			start := `{"sessionUpdate":"tool_call","toolCallId":"x","title":"` + example.tool + `","kind":"` + example.kind + `","rawInput":` + example.input + `}`
			events := toolWire(t, nil, start, `{"sessionUpdate":"tool_call_update","toolCallId":"x","rawOutput":{"content":[{"type":"text","text":"working"}]}}`, `{"sessionUpdate":"tool_call_update","toolCallId":"x","status":"failed","rawOutput":`+string(output)+`}`, `{"sessionUpdate":"tool_call_update","toolCallId":"x","status":"failed"}`)
			data := toolDetail(t, events[2])
			input, _ := data["input"].(string)
			if data["content"] != example.failure || data["kind"] != example.kind || input != example.input || events[2].Status != "failed" {
				t.Fatalf("lost details: %s", events[2].Data)
			}
			if string(events[2].Data) != string(events[3].Data) {
				t.Fatal("status-only update changed detail")
			}
		})
	}
}

func TestToolWireStandardContentAndIndependentFields(t *testing.T) {
	t.Parallel()
	events := toolWire(t, nil, `{"sessionUpdate":"tool_call","toolCallId":"x","kind":"read","rawInput":"path"}`, `{"sessionUpdate":"tool_call_update","toolCallId":"x","content":[{"type":"content","content":{"type":"text","text":"standard"}}],"rawOutput":"duplicate"}`, `{"sessionUpdate":"tool_call_update","toolCallId":"x","locations":[{"path":"a.go"}]}`)
	data := toolDetail(t, events[2])
	if data["content"] != "standard" || data["input"] != "path" || data["kind"] != "read" {
		t.Fatalf("lost independent fields: %s", events[2].Data)
	}
}

func TestToolWireBoundedRedactedOutput(t *testing.T) {
	t.Parallel()
	secret := "secret-credential"
	text := strings.Repeat("中", 16383) + secret + strings.Repeat("文", 6000)
	raw, _ := json.Marshal(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "x", "rawInput": strings.Repeat("a", 20000), "rawOutput": text})
	events := toolWire(t, []string{secret}, string(raw))
	data := toolDetail(t, events[0])
	content, _ := data["content"].(string)
	input, _ := data["input"].(string)
	if !utf8.ValidString(content) || len(input) > 16<<10 || len(content)+len(input) > 64<<10 || data["truncated"] != true || strings.Contains(content, "secret-") {
		t.Fatalf("unsafe bounded output: input=%d content=%d data=%v", len(input), len(content), data["truncated"])
	}
}

func TestToolWireRawShapes(t *testing.T) {
	t.Parallel()
	cases := []struct {
		raw  string
		want string
	}{
		{`[{"type":"text","text":"claude"}]`, "claude"},
		{`{"result":{"content":[{"type":"text","text":"mcp"}]},"error":null}`, "mcp"},
		{`{"content":[{"type":"image","data":"private-base64","mimeType":"image/png"}]}`, "image"},
		{`{"error":{"message":"failed"}}`, "failed"},
		{`[]`, "[]"}, {`""`, ""}, {`{"quoted":"secret\\\"value"}`, "[REDACTED]"},
	}
	for _, test := range cases {
		events := toolWire(t, []string{`secret\"value`}, `{"sessionUpdate":"tool_call","toolCallId":"x","rawOutput":`+test.raw+`}`)
		data := toolDetail(t, events[0])
		content, _ := data["content"].(string)
		if !strings.Contains(content, test.want) || strings.Contains(content, "private-base64") {
			t.Fatalf("raw %s: %s", test.raw, events[0].Data)
		}
	}
}

func TestToolWireDiffTerminalAndLocationLimits(t *testing.T) {
	t.Parallel()
	var content []any
	content = append(content, map[string]any{"type": "diff", "path": "safe.go", "oldText": "old-token", "newText": "new"})
	for range 34 {
		content = append(content, map[string]any{"type": "terminal", "terminalId": "term"})
	}
	var locations []any
	for range 102 {
		locations = append(locations, map[string]any{"path": "safe.go"})
	}
	raw, _ := json.Marshal(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "x", "content": content, "locations": locations, "rawOutput": "must not replace diff"})
	events := toolWire(t, []string{"old-token"}, string(raw))
	data := toolDetail(t, events[0])
	if data["content"] != "" || len(data["terminalIds"].([]any)) != 32 || len(data["locations"].([]any)) != 100 || data["truncated"] != true || strings.Contains(string(events[0].Data), "old-token") {
		t.Fatalf("unsafe structured content: %s", events[0].Data)
	}
}

func TestToolRawStructureLimits(t *testing.T) {
	t.Parallel()
	deeplyNested := any("end")
	for range 24 {
		deeplyNested = []any{deeplyNested}
	}
	cases := []any{deeplyNested, make([]any, 102), map[string]any{"type": "audio", "data": strings.Repeat("binary", 1000)}}
	hugeMap := map[string]any{}
	for i := range 102 {
		hugeMap[strings.Repeat("x", i+1)] = "value"
	}
	cases = append(cases, hugeMap)
	for _, raw := range cases {
		encoded, _ := json.Marshal(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "x", "rawOutput": raw})
		events := toolWire(t, nil, string(encoded))
		if toolDetail(t, events[0])["truncated"] != true {
			t.Fatalf("unbounded structure: %s", events[0].Data)
		}
	}
}

func TestToolWireShortFinalClearsOutputTruncation(t *testing.T) {
	t.Parallel()
	partial, _ := json.Marshal(strings.Repeat("x", 70000))
	events := toolWire(t, nil, `{"sessionUpdate":"tool_call","toolCallId":"x","rawInput":"command"}`, `{"sessionUpdate":"tool_call_update","toolCallId":"x","rawOutput":`+string(partial)+`}`, `{"sessionUpdate":"tool_call_update","toolCallId":"x","rawOutput":"short final"}`)
	if toolDetail(t, events[1])["truncated"] != true || toolDetail(t, events[2])["truncated"] == true {
		t.Fatal("output truncation survived complete replacement")
	}
}

func TestToolWireRichDetailsCannotHideErrorContent(t *testing.T) {
	t.Parallel()
	for range 20 {
		output, _ := json.Marshal(map[string]any{"details": strings.Repeat("x", 100000), "content": []any{map[string]any{"type": "text", "text": "short failure"}}})
		events := toolWire(t, nil, `{"sessionUpdate":"tool_call","toolCallId":"x","rawOutput":`+string(output)+`}`)
		if toolDetail(t, events[0])["content"] != "short failure" {
			t.Fatalf("details hid error: %s", events[0].Data)
		}
	}
}

func TestToolWireExplicitEmptyValuesClearDetails(t *testing.T) {
	t.Parallel()
	events := toolWire(t, nil, `{"sessionUpdate":"tool_call","toolCallId":"x","rawInput":"old input","rawOutput":"old output","locations":[{"path":"old.go"}]}`, `{"sessionUpdate":"tool_call_update","toolCallId":"x","rawInput":"","content":[],"locations":[]}`)
	data := toolDetail(t, events[1])
	if data["input"] != "" || data["content"] != "" || len(data["locations"].([]any)) != 0 || len(data["diffs"].([]any)) != 0 || len(data["terminalIds"].([]any)) != 0 {
		t.Fatalf("explicit empty lost: %s", events[1].Data)
	}
}

func TestToolWireManyDiffsStayBounded(t *testing.T) {
	t.Parallel()
	content := make([]any, 10000)
	for i := range content {
		content[i] = map[string]any{"type": "diff", "path": "a.go", "newText": "new"}
	}
	raw, _ := json.Marshal(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "x", "content": content})
	events := toolWire(t, nil, string(raw))
	data := toolDetail(t, events[0])
	if len(data["diffs"].([]any)) > 100 || data["truncated"] != true || len(events[0].Data) > 64<<10 {
		t.Fatalf("unbounded diff records: %d", len(events[0].Data))
	}
}
