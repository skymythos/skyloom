package sessiontools

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestProjectThreadDetailBoundsHistoryAndOmitsPrivateExecutionFields(t *testing.T) {
	detail := api.Detail{}
	for index := range 14 {
		id := fmt.Sprintf("entry-%02d", index)
		detail.Messages = append(detail.Messages, api.Message{ID: id, Role: "assistant", Text: strings.Repeat("文", 2400)})
		detail.Turns = append(detail.Turns, api.Turn{ID: id, Status: "succeeded", Text: "private request", FailureMessage: "private error"})
	}
	out, err := ProjectThreadDetail(api.Thread{ID: "thread", ReviewStatus: api.ThreadReviewPending}, detail)
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Thread            api.Thread
		Messages          []projectThreadMessage
		Turns             []projectThreadTurn
		MessagesTruncated bool
	}
	if json.Unmarshal(out, &result) != nil || !result.MessagesTruncated || len(result.Messages) != 12 || len(result.Turns) != 12 || result.Messages[0].ID != "entry-02" || result.Turns[11].ID != "entry-13" {
		t.Fatalf("bad bounded projection: %s", out)
	}
	if !utf8.ValidString(result.Messages[0].Text) || !strings.HasPrefix(result.Messages[0].Text, strings.Repeat("文", 2000)+"\n[消息已截断") || result.Thread.ReviewStatus != api.ThreadReviewPending {
		t.Fatal("Unicode truncation or separate review state changed")
	}
	if strings.Contains(string(out), "private request") || strings.Contains(string(out), "private error") {
		t.Fatal("private execution detail leaked")
	}
}

func TestProjectThreadDetailKeepsShortMessagesAndRequiredArrays(t *testing.T) {
	out, err := ProjectThreadDetail(api.Thread{ID: "thread"}, api.Detail{Messages: []api.Message{{Text: "原始消息"}}})
	if err != nil || !strings.Contains(string(out), `"text":"原始消息"`) || !strings.Contains(string(out), `"turns":[]`) || !strings.Contains(string(out), `"messagesTruncated":false`) {
		t.Fatalf("short history=%s err=%v", out, err)
	}
}
