package acpbot

import (
	"encoding/json"
	"io"
	"strings"
	"testing"
)

func TestQuestionReaderPreservesScopeAndUnrelatedFrames(t *testing.T) {
	unrelated := `{"jsonrpc":"2.0","method":"session/update","params":{"x":1}}`
	input := unrelated + "\n" + `{"jsonrpc":"2.0","id":"req-3","method":"elicitation/create","params":{"sessionId":"native-1","toolCallId":"tool","mode":"form","requestedSchema":{"type":"object"}}}` + "\n"
	out, err := io.ReadAll(newQuestionACPReader(strings.NewReader(input)))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if lines[0] != unrelated {
		t.Fatal("unrelated frame changed")
	}
	var frame struct {
		ID     string
		Method string
		Params struct {
			RPCID  string
			Params struct {
				SessionID  string
				ToolCallID string
			}
		}
	}
	if json.Unmarshal([]byte(lines[1]), &frame) != nil || frame.ID != "req-3" || frame.Method != questionExtension || frame.Params.RPCID != "req-3" || frame.Params.Params.SessionID != "native-1" || frame.Params.Params.ToolCallID != "tool" {
		t.Fatalf("scope lost: %s", lines[1])
	}
}
