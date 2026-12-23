package threadpolicy

import (
	"encoding/json"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func TestIsVerificationCommand(t *testing.T) {
	for _, cmd := range []string{
		"GOWORK=off go test ./...",
		"pnpm --dir components/console/web check",
		"npm run test:unit && echo done",
		"python3 -m pytest tests/",
		"make verify-heavy",
		"cargo clippy --all-targets",
	} {
		if !IsVerificationCommand(cmd) {
			t.Fatalf("expected verification command: %q", cmd)
		}
	}
	for _, cmd := range []string{
		"git status",
		"ls -la",
		"cat README.md",
		"go run ./cmd/server",
		"pnpm install",
	} {
		if IsVerificationCommand(cmd) {
			t.Fatalf("unexpected verification command: %q", cmd)
		}
	}
}

func TestSummarizeVerificationsSkipsMCPAndDeduplicates(t *testing.T) {
	records := map[string]*ObservedTool{
		"mcp": {ToolID: "mcp", Sequence: 1, Status: "completed", Kind: "execute", Input: `{"command":"go test ./..."}`, MCP: &native.MCPToolIdentity{Server: "s", Tool: "t"}},
		"t1":  {ToolID: "t1", Sequence: 2, Status: "failed", Kind: "execute", Input: `{"command":"go test ./..."}`},
		"t2":  {ToolID: "t2", Sequence: 3, Status: "completed", Kind: "execute", Input: `{"command":"go test ./..."}`},
	}
	got := SummarizeVerifications("turn-1", records, []string{"mcp", "t1", "t2"})
	if len(got) != 1 || got[0].Status != "passed" || got[0].EvidenceRef != "turn:turn-1/event:3" {
		t.Fatalf("unexpected verifications=%+v", got)
	}
	var rec ObservedTool
	MergeObservedToolEvent(&rec, native.Event{Sequence: 4, Status: "completed", Data: json.RawMessage(`{"kind":"execute","input":"{\"cmd\":\"vitest\"}"}`)})
	if rec.Kind != "execute" || rec.Status != "completed" {
		t.Fatalf("unexpected merged tool=%+v", rec)
	}
}
