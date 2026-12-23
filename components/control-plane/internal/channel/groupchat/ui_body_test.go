package groupchat

import (
	"encoding/json"
	contentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/chatcontent"
	"strings"
	"testing"
)

func TestUIMessageBodyFitsReadBudget(t *testing.T) {
	for _, count := range []int{1, 8} {
		event := gc.Event{Text: strings.Repeat("<", 64<<10)}
		event.Digest = gc.Digest([]byte(event.Text))
		for range count {
			candidate, _ := json.Marshal(map[string]string{"text": strings.Repeat("x", (64<<10)-32)})
			event.UIArtifacts = append(event.UIArtifacts, gc.UIArtifact{ToolCallID: "tool", Candidate: candidate})
		}
		body, err := marshalGroupEvent(event)
		if err != nil || len(body) > maxGroupEventBytes {
			t.Fatalf("count %d: bytes=%d err=%v", count, len(body), err)
		}
		store := &fileBodies{root: t.TempDir()}
		service := &Service{bodies: store}
		digest, putErr := store.Put(t.Context(), "event", body, "application/json")
		if putErr != nil {
			t.Fatal(putErr)
		}
		restored, readErr := service.readEvent(t.Context(), "event", digest)
		if readErr != nil || restored.Text != event.Text || len(restored.UIArtifacts) != count {
			t.Fatal("final serialized body lost output")
		}
	}
}

func TestGroupBodyPersistsFormalContentAndNormalizesLegacy(t *testing.T) {
	candidate := json.RawMessage(`{"schemaVersion":"fusion.ui/1","catalogVersion":"fusion.console/1","spec":{"root":{"component":"Summary","key":"result","props":{}}}}`)
	var composer chatcontent.Composer
	composer.AppendText("说明")
	composer.Present("call", candidate)
	composer.AppendText("结论")
	store := &fileBodies{root: t.TempDir()}
	service := &Service{bodies: store}
	for _, test := range []struct {
		name  string
		event gc.Event
		want  []string
	}{
		{"new ordered", gc.Event{Revision: 1, Text: "说明结论", Content: composer.Parts()}, []string{"text", "ui", "text"}},
		{"legacy", gc.Event{Revision: 2, Text: "结论", UIArtifacts: []gc.UIArtifact{{ToolCallID: "call", Candidate: candidate}}}, []string{"ui", "text"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			test.event.Digest = gc.Digest([]byte(test.event.Text))
			body, err := json.Marshal(test.event)
			if err != nil {
				t.Fatal(err)
			}
			digest, err := store.Put(t.Context(), test.name, body, "application/json")
			if err != nil {
				t.Fatal(err)
			}
			got, err := service.readEvent(t.Context(), test.name, digest)
			if err != nil {
				t.Fatal(err)
			}
			if got.ContentRevision != test.event.Revision || len(got.Content) != len(test.want) {
				t.Fatalf("bad restored message: %#v", got)
			}
			for i, want := range test.want {
				if got.Content[i].Type != want {
					t.Fatalf("part %d = %#v", i, got.Content[i])
				}
			}
		})
	}
	bad := []contentv1.Part{{Type: "ui", ID: "x", ToolCallID: "x", Format: "fusion.ui/1", Candidate: json.RawMessage(`{}`)}}
	if _, err := marshalGroupEvent(gc.Event{Content: bad}); err == nil {
		t.Fatal("invalid UI entered body")
	}
}

func TestLegacyGroupReplayKeepsIdentityAndContentChecks(t *testing.T) {
	candidate := json.RawMessage(`{"schemaVersion":"fusion.ui/1","catalogVersion":"fusion.console/1","spec":{"root":{"component":"Summary","key":"result","props":{}}}}`)
	legacy := SendRequest{GroupChatID: "group", TopicID: "topic", Text: "结论", UIArtifacts: []gc.UIArtifact{{ToolCallID: "call", Candidate: candidate}}}
	prior := sendRequestDigest("owner", "author", legacy, "", 0, false)
	event := gc.Event{Text: legacy.Text, UIArtifacts: legacy.UIArtifacts, Content: groupLegacyContent(legacy.Text, legacy.UIArtifacts)}
	newRequest := legacy
	newRequest.UIArtifacts = nil
	newRequest.Content = chatcontent.Clone(event.Content)
	if !matchesLegacySend(prior, "owner", "author", newRequest, "", 0, false, event) {
		t.Fatal("unchanged legacy output was not replayed")
	}
	changed := newRequest
	changed.Text = "被替换的结论"
	if matchesLegacySend(prior, "owner", "author", changed, "", 0, false, event) {
		t.Fatal("changed text reused prior receipt")
	}
	changed = newRequest
	changed.Content = chatcontent.Clone(newRequest.Content)
	changed.Content[0].Candidate = json.RawMessage(`{}`)
	if matchesLegacySend(prior, "owner", "author", changed, "", 0, false, event) {
		t.Fatal("changed content reused prior receipt")
	}
}

func TestGroupExplicitEmptyContentDoesNotRestoreOldText(t *testing.T) {
	event := gc.Event{Revision: 2, Text: "stale", Digest: gc.Digest([]byte("stale")), Content: []contentv1.Part{}}
	body, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"content":[]`) {
		t.Fatalf("empty content lost: %s", body)
	}
	store := &fileBodies{root: t.TempDir()}
	digest, err := store.Put(t.Context(), "event", body, "application/json")
	if err != nil {
		t.Fatal(err)
	}
	got, err := (&Service{bodies: store}).readEvent(t.Context(), "event", digest)
	if err != nil || got.Content == nil || len(got.Content) != 0 {
		t.Fatalf("empty content fell back to text: %#v, %v", got, err)
	}
}
func TestUIMessageBodyRejectsOversizedCandidate(t *testing.T) {
	raw, _ := json.Marshal(strings.Repeat("x", 64<<10))
	if _, err := marshalGroupEvent(gc.Event{Text: "正文", UIArtifacts: []gc.UIArtifact{{ToolCallID: "tool", Candidate: raw}}}); err == nil {
		t.Fatal("accepted oversized artifact")
	}
}
