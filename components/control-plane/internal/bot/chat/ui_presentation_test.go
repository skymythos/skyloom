package workspaceagent_test

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/sessiontools"
)

func TestPresentationToolExecution(t *testing.T) {
	var collected []workspaceagent.UIArtifact
	tools, err := workspaceagent.PresentationTools(func(a workspaceagent.UIArtifact) { collected = append(collected, a) })
	if err != nil || len(tools) != 1 {
		t.Fatalf("tools=%v err=%v", len(tools), err)
	}
	tool := tools[0]
	if d := tool.Definition(); d.Kind != agentruntime.RuntimeToolQuery || d.ProviderName() != "skymythos_ui_present__v1" {
		t.Fatalf("definition=%+v", d)
	}
	call := agentruntime.RuntimeToolCall{WorkspaceID: "workspace-a", TurnID: "turn-a", SourceCallID: "source-call-a", Name: "skymythos_ui_present__v1", Arguments: json.RawMessage(`{"schemaVersion":"fusion.ui/1","catalogVersion":"fusion.console/1","spec":{"root":{"component":"Stack","key":"stack","props":{"direction":"column","gap":"small"},"children":[{"component":"Row","key":"row","children":[{"component":"Metric","key":"metric","props":{"label":"评分","value":79,"unit":"分","tone":"positive"}}]},{"component":"Summary","key":"summary","props":{"title":"结果","text":"完成"}}]}}}`)}
	output, err := tool.Execute(context.Background(), call)
	if err != nil || len(collected) != 1 || collected[0].ToolCallID != call.SourceCallID {
		t.Fatalf("output=%s collected=%+v err=%v", output, collected, err)
	}
	var result map[string]any
	if err := json.Unmarshal(output, &result); err != nil {
		t.Fatal(err)
	}
	if _, exists := result["workspaceId"]; exists || !reflect.DeepEqual(output, collected[0].Candidate) {
		t.Fatalf("output=%s collected=%s", output, collected[0].Candidate)
	}
	call.Arguments = json.RawMessage(`{"schemaVersion":"fusion.ui/1","catalogVersion":"fusion.console/1","spec":{"root":{"component":"Button"}}}`)
	if output, err = tool.Execute(context.Background(), call); err == nil || len(output) != 0 || len(collected) != 1 {
		t.Fatalf("invalid output=%s err=%v collected=%d", output, err, len(collected))
	}
	noCollector, err := workspaceagent.PresentationTools(nil)
	if err != nil {
		t.Fatal(err)
	}
	call.Arguments = json.RawMessage(`{"schemaVersion":"fusion.ui/1","catalogVersion":"fusion.console/1","spec":{"root":"text"}}`)
	if _, err := noCollector[0].Execute(context.Background(), call); err != nil {
		t.Fatal(err)
	}
}

func TestPresentationValidationBoundaries(t *testing.T) {
	envelope := func(root string) json.RawMessage {
		return json.RawMessage(`{"schemaVersion":"fusion.ui/1","catalogVersion":"fusion.console/1","spec":{"root":` + root + `}}`)
	}
	cases := []struct {
		name string
		raw  json.RawMessage
		want bool
	}{
		{"stack", envelope(`{"component":"Stack","key":"x","props":{"direction":"row","gap":"large"},"children":["text"]}`), true},
		{"metric string", envelope(`{"component":"Metric","key":"metric","props":{"label":"x","value":"ok","tone":"neutral"}}`), true},
		{"bad json", json.RawMessage(`{`), false},
		{"oversize", json.RawMessage(strings.Repeat("x", 65537)), false},
		{"bad schema", json.RawMessage(`{"schemaVersion":"bad","catalogVersion":"fusion.console/1","spec":{"root":"x"}}`), false},
		{"summary type", json.RawMessage(`{"schemaVersion":"fusion.ui/1","catalogVersion":"fusion.console/1","summary":1,"spec":{"root":"x"}}`), false},
		{"summary length", json.RawMessage(`{"schemaVersion":"fusion.ui/1","catalogVersion":"fusion.console/1","summary":"` + strings.Repeat("x", 4097) + `","spec":{"root":"x"}}`), false},
		{"spec type", json.RawMessage(`{"schemaVersion":"fusion.ui/1","catalogVersion":"fusion.console/1","spec":[]}`), false},
		{"spec extra", json.RawMessage(`{"schemaVersion":"fusion.ui/1","catalogVersion":"fusion.console/1","spec":{"root":"x","extra":1}}`), false},
		{"bad node", envelope(`42`), false},
		{"bad item field", envelope(`{"component":"Row","key":"row","onclick":"x"}`), false},
		{"bad props", envelope(`{"component":"Row","key":"row","props":[]}`), false},
		{"unknown prop", envelope(`{"component":"Row","key":"row","props":{"onclick":"x"}}`), false},
		{"bad key", envelope(`{"component":"Row","key":""}`), false},
		{"long key", envelope(`{"component":"Row","key":"` + strings.Repeat("x", 129) + `"}`), false},
		{"bad direction", envelope(`{"component":"Stack","key":"stack","props":{"direction":"up"}}`), false},
		{"bad gap", envelope(`{"component":"Row","key":"row","props":{"gap":"huge"}}`), false},
		{"bad prop type", envelope(`{"component":"Row","key":"row","props":{"gap":1}}`), false},
		{"missing title", envelope(`{"component":"Summary","key":"summary","props":{"text":"x"}}`), false},
		{"empty text", envelope(`{"component":"Summary","key":"summary","props":{"title":"x","text":""}}`), false},
		{"long title", envelope(`{"component":"Summary","key":"summary","props":{"title":"` + strings.Repeat("x", 2049) + `","text":"x"}}`), false},
		{"missing label", envelope(`{"component":"Metric","key":"metric","props":{"value":1}}`), false},
		{"long label", envelope(`{"component":"Metric","key":"metric","props":{"label":"` + strings.Repeat("x", 1025) + `","value":1}}`), false},
		{"missing value", envelope(`{"component":"Metric","key":"metric","props":{"label":"x"}}`), false},
		{"empty value", envelope(`{"component":"Metric","key":"metric","props":{"label":"x","value":""}}`), false},
		{"numeric range", envelope(`{"component":"Metric","key":"metric","props":{"label":"x","value":1000000000000001}}`), false},
		{"long unit", envelope(`{"component":"Metric","key":"metric","props":{"label":"x","value":1,"unit":"` + strings.Repeat("x", 65) + `"}}`), false},
		{"bad tone", envelope(`{"component":"Metric","key":"metric","props":{"label":"x","value":1,"tone":"urgent"}}`), false},
		{"long text node", envelope(`"` + strings.Repeat("x", 32769) + `"`), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, got := sessiontools.ValidatePresentation(tc.raw)
			if got != tc.want {
				t.Fatalf("valid=%v want %v", got, tc.want)
			}
		})
	}
}

func TestPresentationToolRejectsInvalidKeys(t *testing.T) {
	var collected []workspaceagent.UIArtifact
	tools, err := workspaceagent.PresentationTools(func(a workspaceagent.UIArtifact) { collected = append(collected, a) })
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"missing":            `{"component":"Row"}`,
		"index":              `{"component":"Row","key":"12"}`,
		"hash":               `{"component":"Row","key":"abcdef1234567890"}`,
		"invalid character":  `{"component":"Row","key":"bad key"}`,
		"duplicate siblings": `{"component":"Stack","key":"root","children":[{"component":"Row","key":"same"},[{"component":"Row","key":"same"}]]}`,
		"nul prop":           `{"component":"Summary","key":"result","props":{"title":"a\u0000b","text":"ok"}}`,
	}
	for name, root := range cases {
		t.Run(name, func(t *testing.T) {
			call := agentruntime.RuntimeToolCall{WorkspaceID: "workspace-a", TurnID: "turn-a", Name: "skymythos_ui_present__v1", Arguments: json.RawMessage(`{"schemaVersion":"fusion.ui/1","catalogVersion":"fusion.console/1","spec":{"root":` + root + `}}`)}
			output, err := tools[0].Execute(context.Background(), call)
			if err == nil || len(output) != 0 || len(collected) != 0 {
				t.Fatalf("output=%s err=%v collected=%v", output, err, collected)
			}
		})
	}
}
