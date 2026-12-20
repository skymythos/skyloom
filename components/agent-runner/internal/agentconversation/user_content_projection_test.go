package agentconversation

import (
	"testing"

	contentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
)

func TestNativeQueuedUserContentProjectsLatestEditedText(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	q := fixture("queued-content")
	q.Message.Content = []contentv1.Part{{Type: "text", Text: "调用方伪造的旧正文"}}
	q.Message.ContentRevision = 100
	accepted, _, err := s.Accept(t.Context(), q, "queued-content")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.EditQueued(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, q.Turn.ID, "编辑后的正文", accepted.Turn.Revision); err != nil {
		t.Fatal(err)
	}
	detail, err := s.Detail(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID)
	if err != nil || len(detail.Messages) != 1 {
		t.Fatalf("edited user message=%+v %v", detail, err)
	}
	message := detail.Messages[0]
	if message.Text != "编辑后的正文" || len(message.Content) != 1 || message.Content[0].Text != message.Text || message.ContentRevision != 0 {
		t.Fatalf("edited Text and formal content differ: %+v", message)
	}
}
