package groupchat

import (
	"errors"
	"strings"
	"testing"

	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
)

func TestCollectionAttachmentReferenceIsImmutableAndBoundToOriginalMessage(t *testing.T) {
	s, _, _, _ := serviceFixture(t)
	r := collectionRequest()
	a := gc.Attachment{ID: strings.Repeat("a", 64), MessageID: r.ExternalMessageID, ResourceKey: "file-key", Name: "plan.docx", Kind: "file"}
	r.Attachments = []gc.Attachment{a}
	first, err := s.Collect(t.Context(), r)
	if err != nil || len(first.Event.Attachments) != 1 {
		t.Fatalf("%+v %v", first, err)
	}
	prior, err := s.Collect(t.Context(), r)
	if err != nil || prior.Event.MessageID != first.Event.MessageID || !prior.Replayed {
		t.Fatalf("%+v %v", prior, err)
	}
	r.Attachments[0].ResourceKey = "other-key"
	if _, err = s.Collect(t.Context(), r); !errors.Is(err, ErrConflict) {
		t.Fatal("changed accepted resource", err)
	}
	for _, bad := range []gc.Attachment{{ID: "../unsafe", MessageID: a.MessageID, Kind: "file"}, {ID: strings.Repeat("z", 64), MessageID: a.MessageID, ResourceKey: "file-key", Kind: "file"}, {ID: a.ID, MessageID: "foreign-message", ResourceKey: a.ResourceKey, Kind: a.Kind}, {ID: a.ID, MessageID: a.MessageID, ResourceKey: "../escape", Kind: a.Kind}, {ID: a.ID, MessageID: a.MessageID, ResourceKey: a.ResourceKey, Kind: "audio"}} {
		r.Attachments = []gc.Attachment{bad}
		if _, err = s.Collect(t.Context(), r); !errors.Is(err, ErrInvalid) {
			t.Fatal("invalid reference accepted", bad, err)
		}
	}
	r.Attachments = []gc.Attachment{a, a}
	if _, err = s.Collect(t.Context(), r); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	r.Attachments = make([]gc.Attachment, 21)
	if _, err = s.Collect(t.Context(), r); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}

func TestHistoricalAttachmentSurvivesDiscussionCompaction(t *testing.T) {
	s := gc.Snapshot{}
	for i := range 70 {
		s.Messages = append(s.Messages, gc.Event{Seq: int64(i + 1), MessageID: "message", Text: "discussion"})
	}
	s.Messages[0].MessageID = "upload-message"
	s.Messages[0].ExternalAuthor = &gc.ExternalAuthor{Provider: "lark", Subject: "unbound"}
	s.Messages[0].Attachments = []gc.Attachment{{ID: "original-material", MessageID: "om-upload", Name: "plan.pdf"}}
	if err := compactSnapshot(&s); err != nil {
		t.Fatal(err)
	}
	if len(s.Messages) != 64 || len(s.MaterialMessages) != 1 || s.MaterialMessages[0].Author != "lark:unbound" || s.MaterialMessages[0].Seq != 1 {
		t.Fatalf("lost source: %+v", s)
	}
	frozen := gc.SnapshotDigest(s)
	s.MaterialMessages[0].Attachments[0].ResourceKey = "changed"
	if frozen == gc.SnapshotDigest(s) {
		t.Fatal("historical attachment omitted from ACK digest")
	}
}
