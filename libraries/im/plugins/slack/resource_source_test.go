package slack

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
)

func TestMessageResourceSourceChecksOwnershipAndPermalink(t *testing.T) {
	for _, tc := range []struct {
		name, info, result, want string
		calls                    int
	}{
		{"valid", goodFileInfo, `{"ok":true,"channel":"C1","permalink":"https://team.slack.com/archives/C1/p123"}`, "https://team.slack.com/archives/C1/p123", 2},
		{"foreign file", strings.Replace(goodFileInfo, "12.3", "12.4", 1), "", "", 1},
		{"missing permission", goodFileInfo, `{"ok":false,"error":"missing_scope"}`, "", 2},
		{"other channel", goodFileInfo, `{"ok":true,"channel":"C2","permalink":"https://team.slack.com/archives/C1/p123"}`, "", 2},
		{"wrong message", goodFileInfo, `{"ok":true,"channel":"C1","permalink":"https://team.slack.com/archives/C1/p124"}`, "", 2},
		{"external host", goodFileInfo, `{"ok":true,"channel":"C1","permalink":"https://team.slack.com.evil.com/archives/C1/p123"}`, "", 2},
		{"private file url", goodFileInfo, `{"ok":true,"channel":"C1","permalink":"https://files.slack.com/files-pri/T1/F1/report"}`, "", 2},
		{"insecure", goodFileInfo, `{"ok":true,"channel":"C1","permalink":"http://team.slack.com/archives/C1/p123"}`, "", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			client := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.Host != "slack.com" || r.Header.Get("Authorization") != "Bearer token" {
					t.Fatalf("request=%v", r.URL)
				}
				body := tc.info
				if r.URL.Path == "/api/chat.getPermalink" {
					if r.URL.Query().Get("channel") != "C1" || r.URL.Query().Get("message_ts") != "12.3" {
						t.Fatalf("query=%v", r.URL.Query())
					}
					body = tc.result
				} else if r.URL.Path != "/api/files.info" {
					t.Fatalf("path=%s", r.URL.Path)
				}
				return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			a := groupcontext.Attachment{MessageID: "12.3", ResourceKey: "F1", Kind: "file"}
			got, err := messageResourceSource(t.Context(), client, "token", "C1", a)
			if got != tc.want || calls != tc.calls || tc.want == "" && !errors.Is(err, ErrResourceAccess) || tc.want != "" && err != nil {
				t.Fatalf("got=%q err=%v calls=%d", got, err, calls)
			}
		})
	}
}
