package chatcontent

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	content "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
)

func document(text string) json.RawMessage {
	return json.RawMessage(`{"schemaVersion":"fusion.ui/1","catalogVersion":"fusion.console/1","spec":{"root":{"component":"Summary","key":"result","props":{"title":"结果","text":"` + text + `"}}}}`)
}

func TestComposerPreservesOrderedBodyAndUpdatesInPlace(t *testing.T) {
	var result Composer
	result.AppendText("说明")
	if !result.Present("call", document("结果")) {
		t.Fatal("valid UI rejected")
	}
	result.AppendText("结论")
	parts := result.Parts()
	if got := []string{parts[0].Type, parts[1].Type, parts[2].Type}; !reflect.DeepEqual(got, []string{"text", "ui", "text"}) {
		t.Fatal(got)
	}
	if Text(parts) != "说明结论" || parts[1].Revision != 1 {
		t.Fatal(parts)
	}
	result.Present("call", document("结果"))
	if result.Parts()[1].Revision != 1 {
		t.Fatal("duplicate result advanced revision")
	}
	result.Present("call", document("更新"))
	if got := result.Parts(); len(got) != 3 || got[1].Revision != 2 {
		t.Fatal(got)
	}
	parts[1].Candidate[0] = '!'
	if !json.Valid(result.Parts()[1].Candidate) {
		t.Fatal("snapshot aliases producer state")
	}
	result.RemoveUI("call")
	if got := result.Parts(); len(got) != 2 || Text(got) != "说明结论" {
		t.Fatal(got)
	}
}

func TestDocumentUsesProtocolAndNeverModelIdentity(t *testing.T) {
	var payload map[string]any
	if err := json.Unmarshal(document("结果"), &payload); err != nil {
		t.Fatal(err)
	}
	payload["source"], payload["artifactId"], payload["revision"] = "untrusted", "fake", 999
	raw, _ := json.Marshal(payload)
	clean, ok := Document(raw)
	if !ok || strings.Contains(string(clean), "untrusted") || strings.Contains(string(clean), "revision") {
		t.Fatal(string(clean), ok)
	}
	for _, invalid := range []json.RawMessage{nil, json.RawMessage(`{"spec":{}}`), json.RawMessage(`{"schemaVersion":"a2ui/1.0","catalogVersion":"fusion.console/1","spec":{"root":[]}}`), json.RawMessage(strings.Repeat("x", MaxUIBytes+1)), json.RawMessage(`{"schemaVersion":"fusion.ui/1","catalogVersion":"fusion.console/1","spec":{"root":null}}`)} {
		if _, accepted := Document(invalid); accepted {
			t.Fatal("invalid document accepted", string(invalid[:min(len(invalid), 80)]))
		}
	}
}

func TestFromResultUIOnlyAndBoundedParts(t *testing.T) {
	var result Composer
	for i := range MaxUIParts {
		if !result.Present(string(rune('a'+i)), document("结果")) {
			t.Fatal(i)
		}
	}
	if result.Present("overflow", document("结果")) {
		t.Fatal("UI budget exceeded")
	}
	if !result.Present("a", document("更新")) {
		t.Fatal("existing part cannot update at budget")
	}
	parts := FromResult("", []content.Artifact{{ToolCallID: "call", Candidate: document("结果")}})
	if len(parts) != 1 || parts[0].Type != content.UIPart || Text(parts) != "" {
		t.Fatal(parts)
	}
	if got := Artifacts(parts); len(got) != 1 || got[0].ToolCallID != "call" {
		t.Fatal(got)
	}
}

func TestComposerIDsAreStableUniqueAfterRemoval(t *testing.T) {
	compose := func() []content.Part {
		var result Composer
		result.AppendText("第一段")
		result.Present("text-1", document("结果"))
		result.AppendText("第二段")
		result.Present("remove", document("暂存"))
		result.RemoveUI("remove")
		result.Present("last", document("最后"))
		result.AppendText("第三段")
		return result.Parts()
	}
	parts := compose()
	if !reflect.DeepEqual(parts, compose()) {
		t.Fatal("history replay changed part identity")
	}
	seen := make(map[string]bool)
	for _, part := range parts {
		if part.ID == "" || len(part.ID) > 128 || seen[part.ID] {
			t.Fatalf("duplicate part identity: %+v", parts)
		}
		seen[part.ID] = true
	}
	var long Composer
	if !long.Present(strings.Repeat("界", 42), document("结果")) || len(long.Parts()[0].ID) > 128 {
		t.Fatal("valid tool identity cannot bind to the renderer")
	}
}
