package slack

import (
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

func TestFileShareMessageKeepsDownloadReferenceAndStableAttachmentID(t *testing.T) {
	a, _, seen, _ := fixture(t)
	share := strings.Replace(humanEnvelope, `"type":"message"`, `"type":"message","subtype":"file_share"`, 1)
	share = strings.Replace(share, `"text":"help"`, `"text":"","files":[{"id":"F1","name":"plan.txt","url_private":"https://secret.invalid/file"},{"id":"F1"},{"id":"bad/file"}]`, 1)
	group := strings.Replace(share, `"channel_type":"im"`, `"channel_type":"channel"`, 1)
	reshare := strings.Replace(group, `"ts":"12.3"`, `"ts":"13.4"`, 1)
	for _, body := range []string{group, group, reshare, share} {
		w := httptest.NewRecorder()
		a.ServeHTTP(w, signed(a, body, 12345))
		if w.Code != http.StatusOK {
			t.Fatalf("file share status = %d", w.Code)
		}
	}
	if len(*seen) != 4 {
		t.Fatalf("accepted events = %d", len(*seen))
	}
	for _, event := range *seen {
		if !event.Valid() || !event.UnsupportedContent || event.Text != "" || event.MentionedBot || len(event.Attachments) != 1 || strings.Contains(string(event.Payload), "secret.invalid") {
			t.Fatalf("unexpected file-only event: %+v", event)
		}
		file := event.Attachments[0]
		id, err := hex.DecodeString(file.ID)
		if err != nil || len(id) != 32 || file.ResourceKey != "F1" || file.MessageID != event.ExternalMessageID || file.Name != "plan.txt" || file.Kind != "file" {
			t.Fatalf("unexpected attachment: %+v", file)
		}
	}
	first, replay, later, direct := (*seen)[0], (*seen)[1], (*seen)[2], (*seen)[3]
	if first.ChatType != imgateway.ChatTypeGroup || first.Attachments[0] != replay.Attachments[0] || first.Attachments[0].ID == later.Attachments[0].ID || direct.ChatType != imgateway.ChatTypeDirect {
		t.Fatalf("unexpected chat type or attachment stability: %+v", *seen)
	}
}

func TestFileShareDoesNotAdmitMalformedOrNonHumanEvents(t *testing.T) {
	a, _, seen, _ := fixture(t)
	f := strings.Replace(humanEnvelope, `"type":"message"`, `"type":"message","subtype":"file_share","files":[{"id":"F1"}]`, 1)
	for _, body := range []string{
		strings.Replace(f, `"id":"F1"`, `"id":"path/F1"`, 1),
		strings.Replace(f, `,"files":[{"id":"F1"}]`, "", 1),
		strings.Replace(f, `"subtype":"file_share"`, `"subtype":"file_comment"`, 1),
		strings.Replace(f, `"type":"message"`, `"type":"app_mention"`, 1),
		strings.Replace(f, `"user":"U1"`, `"user":"U1","bot_id":"B1"`, 1),
		strings.Replace(f, `"user":"U1"`, `"user":"U1","edited":{"user":"U1"}`, 1),
	} {
		w := httptest.NewRecorder()
		a.ServeHTTP(w, signed(a, body, 12345))
		if w.Code != http.StatusOK || len(*seen) != 0 {
			t.Fatalf("accepted non-file or non-human event: status=%d body=%s", w.Code, body)
		}
	}
}

func TestFileShareWithCaptionKeepsNativeThreadAndMention(t *testing.T) {
	a, _, seen, _ := fixture(t)
	body := strings.Replace(humanEnvelope, `"type":"message"`, `"type":"message","subtype":"file_share","files":[{"id":"F1"}]`, 1)
	body = strings.Replace(body, `"channel_type":"im","text":"help"`, `"channel_type":"channel","thread_ts":"11.0","text":"<@UBOT> summarize"`, 1)
	w := httptest.NewRecorder()
	a.ServeHTTP(w, signed(a, body, 12345))
	if w.Code != http.StatusOK || len(*seen) != 1 {
		t.Fatalf("file share status=%d events=%d", w.Code, len(*seen))
	}
	event := (*seen)[0]
	if event.UnsupportedContent || event.Text != "summarize" || !event.MentionedBot || !event.ReplyInThread || event.ExternalThreadID != "11.0" || len(event.Attachments) != 1 {
		t.Fatalf("unexpected caption event: %+v", event)
	}
}
