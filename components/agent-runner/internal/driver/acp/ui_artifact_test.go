package acpdriver

import (
	"encoding/json"
	"strings"
	"testing"

	acpsdk "github.com/coder/acp-go-sdk"
)

func TestSessionUIArtifactPreservesCompleteResult(t *testing.T) {
	raw := `{"schemaVersion":"fusion.ui/1","catalogVersion":"fusion.console/1","spec":{"root":{"component":"Summary","props":{"title":"result","text":"` + strings.Repeat("x", 6000) + `TAIL"}}}}`
	var object any
	if err := json.Unmarshal([]byte(raw), &object); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		content []acpsdk.ToolCallContent
		output  any
	}{
		{"string output", nil, raw},
		{"structured output", nil, object},
		{"content after invalid output", []acpsdk.ToolCallContent{acpsdk.ToolContent(acpsdk.TextBlock(raw))}, "truncated preview"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := sessionUIArtifact(tc.content, tc.output)
			if !json.Valid(got) || len(got) <= 4096 || !strings.Contains(string(got), "TAIL") {
				t.Fatalf("complete artifact lost: bytes=%d", len(got))
			}
		})
	}
}

func TestSessionUIArtifactRejectsIncompleteAndImplicitResults(t *testing.T) {
	for _, output := range []any{nil, make(chan int), "```json\n{}\n```", `{"schemaVersion":"other"}`, `{"schemaVersion":1}`, strings.Repeat("x", 64<<10+1)} {
		if got := sessionUIArtifact(nil, output); got != nil {
			t.Fatal("accepted non-protocol or oversized result")
		}
	}
}
