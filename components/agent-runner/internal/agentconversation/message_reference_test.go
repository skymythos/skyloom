package agentconversation

import (
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// 忙中输入保留快照并复用主执行，重放不产生第二条消息。
func TestMessageReferenceMainInputPersistence(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	c, root := mainInputFixture(t, s)
	q := mainInputCandidate(c, "quoted-input")
	q.Message.MessageReference = &api.MessageReference{ConversationID: c.ID, MessageID: "source", Role: "assistant", Text: "quoted"}
	a, fresh, err := s.AcceptMainInput(t.Context(), q, "quoted-input")
	if err != nil || fresh || a.Turn.ID != root.ID || a.Message.MessageReference == nil || a.Message.MessageReference.Text != "quoted" {
		t.Fatalf("accept=%+v fresh=%v err=%v", a, fresh, err)
	}
	_, message, _, err := s.mainInput(t.Context(), c.WorkspaceID, c.ID, a.MainInput.ID)
	if err != nil || message.MessageReference == nil || message.MessageReference.Text != "quoted" {
		t.Fatalf("stored=%+v err=%v", message, err)
	}
	replay, _, err := s.AcceptMainInput(t.Context(), q, "quoted-input")
	if err != nil || replay.Message.ID != a.Message.ID {
		t.Fatalf("replay=%+v err=%v", replay, err)
	}
}

// 失败重试复用持久消息；重启后仍须读到原冻结引用。
func TestMessageReferenceSurvivesRetryAndRestart(t *testing.T) {
	t.Parallel()
	root := canonicalTemp(t)
	s, err := Open(root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	seed := fixture("reference-source")
	seed.Message.MessageReference = &api.MessageReference{ConversationID: seed.Conversation.ID, MessageID: "old", Role: "assistant", Text: "frozen"}
	source := failedSource(t, s, "reference-source", seed)
	q := retryFixture(source, "reference-retry")
	q.Message.MessageReference = source.Message.MessageReference
	retry, fresh, err := s.Accept(t.Context(), q, "reference-retry")
	if err != nil || !fresh || retry.Message.MessageReference == nil || retry.Message.MessageReference.Text != "frozen" {
		t.Fatalf("retry=%+v fresh=%v err=%v", retry.Message, fresh, err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	persisted, err := s.Find(t.Context(), "workspace", "reference-retry")
	if err != nil || persisted.Message.MessageReference == nil || persisted.Message.MessageReference.Text != "frozen" {
		t.Fatalf("persisted=%+v err=%v", persisted.Message, err)
	}
}
