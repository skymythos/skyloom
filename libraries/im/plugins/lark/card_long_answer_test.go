package lark

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"

	lark "github.com/larksuite/oapi-sdk-go/v3"
)

func TestLongAnswerPreviewPreservesUTF8AndAnnouncesFullFile(t *testing.T) {
	answer := strings.Repeat("中文回答。", 2000)
	preview := previewCardAnswer(answer)
	if !utf8.ValidString(preview) || !strings.Contains(preview, "完整 Markdown 文件") || len(preview) >= len(answer) {
		t.Fatalf("bad preview length=%d", len(preview))
	}
	if previewCardAnswer("short") != "short" {
		t.Fatal("short answer changed")
	}
}

func TestOfficialCardAndAnswerFileOpenAPI(t *testing.T) {
	var upload, reply, patch int
	answer := strings.Repeat("完整回复\n", 3000)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/open-apis/auth/v3/tenant_access_token/internal":
			_, _ = io.WriteString(w, `{"code":0,"tenant_access_token":"test-tenant-token","expire":7200}`)
		case "/open-apis/im/v1/files":
			upload++
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				t.Error(err)
				w.WriteHeader(400)
				return
			}
			if r.FormValue("file_type") != "stream" || r.FormValue("file_name") != "agent-reply.md" {
				t.Errorf("upload fields=%v", r.Form)
			}
			file, _, err := r.FormFile("file")
			if err != nil {
				t.Error(err)
				return
			}
			defer file.Close()
			raw, _ := io.ReadAll(file)
			if string(raw) != answer {
				t.Error("full answer was truncated")
			}
			_, _ = io.WriteString(w, `{"code":0,"data":{"file_key":"file-test"}}`)
		case "/open-apis/im/v1/messages/thread-1/reply":
			reply++
			var body map[string]any
			if json.NewDecoder(r.Body).Decode(&body) != nil {
				t.Error("invalid reply body")
			}
			if body["uuid"] != "fixed-operation" || body["reply_in_thread"] != true {
				t.Errorf("reply dedupe/thread=%v", body)
			}
			if reply == 1 && body["msg_type"] != "interactive" {
				t.Errorf("card msg_type=%v", body["msg_type"])
			}
			if reply > 1 && (body["msg_type"] != "file" || body["content"] != `{"file_key":"file-test"}`) {
				t.Errorf("file reply=%v", body)
			}
			_, _ = io.WriteString(w, `{"code":0,"data":{"message_id":"card-1"}}`)
		case "/open-apis/im/v1/messages/card-1":
			patch++
			if r.Method != http.MethodPatch {
				t.Error("card update was not PATCH")
			}
			_, _ = io.WriteString(w, `{"code":0}`)
		default:
			t.Errorf("unexpected API %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	client := lark.NewClient("card-contract-app", "test-secret", lark.WithOpenBaseUrl(server.URL))
	card, err := RenderProgressCard(ProgressCard{TurnStatus: "running", Answer: "Hello"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = (larkCardCreator{client: client}).CreateCard(t.Context(), "thread-1", card, "fixed-operation"); err != nil {
		t.Fatal(err)
	}
	if err = (larkCardPatcher{client: client}).PatchCard(t.Context(), "card-1", card); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err = (larkLongAnswerSender{client: client}).SendLongAnswer(t.Context(), "thread-1", answer, "fixed-operation"); err != nil {
			t.Fatal(err)
		}
	}
	if upload != 2 || reply != 3 || patch != 1 {
		t.Fatalf("calls upload=%d reply=%d patch=%d", upload, reply, patch)
	}
}
