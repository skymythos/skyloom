package development

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func injectNativeBurst(t *testing.T, script string, count int) {
	t.Helper()
	data, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	marker := " elif method=='session/prompt':"
	injection := marker + fmt.Sprintf(`
  for i in range(%d):
   print(json.dumps({'jsonrpc':'2.0','method':'session/update','params':{'sessionId':p['sessionId'],'update':{'sessionUpdate':'agent_message_chunk','content':{'type':'text','text':'片'}}}}),flush=True)`, count)
	if err := os.WriteFile(script, []byte(strings.Replace(string(data), marker, injection, 1)), 0700); err != nil {
		t.Fatal(err)
	}
}

func awaitBurstTurn(t *testing.T, call func(api.Request) json.RawMessage, id string, after *uint64) {
	t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	var nativeSequence uint64
	for time.Now().Before(deadline) {
		var events []api.Event
		raw := call(api.Request{Operation: api.OperationEventsWatch, WorkspaceID: "workspace", ConversationID: "conversation", AfterCursor: *after, Limit: 256})
		if err := json.Unmarshal(raw, &events); err != nil {
			t.Fatal(err)
		}
		for _, event := range events {
			if event.Cursor <= *after {
				t.Fatalf("nonmonotonic cursor: %d after %d", event.Cursor, *after)
			}
			*after = event.Cursor
			if event.TurnID != id {
				continue
			}
			switch event.Type {
			case "agent.acp":
				var frame native.Event
				if err := json.Unmarshal(event.Data, &frame); err != nil || frame.Sequence != nativeSequence+1 {
					t.Fatalf("native sequence=%d after %d: %v", frame.Sequence, nativeSequence, err)
				}
				nativeSequence = frame.Sequence
			case "turn.succeeded":
				if nativeSequence < 5001 {
					t.Fatalf("burst history incomplete: %d frames", nativeSequence)
				}
				return
			case "turn.failed", "turn.canceled":
				t.Fatalf("burst turn %s ended %s: %s", id, event.Type, event.Data)
			}
		}
	}
	t.Fatal("burst event stream timed out")
}

func removeConversationProjection(t *testing.T, root string) {
	t.Helper()
	base := filepath.Join(root, ".fusion", "conversations", "conversations.sqlite")
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := os.Remove(base + suffix); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
}
