package dingtalk

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

func TestDingTalkInboundMediaCachesCodeAndDownloads(t *testing.T) {
	var dlReq map[string]string
	var fileSrv *httptest.Server
	fileSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.0/oauth2/accessToken":
			_, _ = w.Write([]byte(`{"accessToken":"tok"}`))
		case "/v1.0/robot/messageFiles/download":
			_ = json.NewDecoder(r.Body).Decode(&dlReq)
			_, _ = w.Write([]byte(`{"downloadUrl":"` + fileSrv.URL + `/blob"}`))
		case "/blob":
			_, _ = w.Write([]byte("FILE_BYTES"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer fileSrv.Close()

	picEvent := handleContentCallback(t, contentCallback(t, "1", "picture", `{"downloadCode":"secret-pic-code"}`, false))
	if !picEvent.UnsupportedContent || len(picEvent.Attachments) != 1 || picEvent.Attachments[0].Kind != "image" {
		t.Fatalf("picEvent=%+v", picEvent)
	}
	if strings.Contains(string(picEvent.Payload), "secret-pic-code") || strings.Contains(picEvent.Attachments[0].ResourceKey, "secret-pic-code") {
		t.Fatal("downloadCode leaked into payload or resourceKey")
	}

	// Verify richText with normal text + picture extracts both and skips setupCommand.
	mixed := handleContentCallback(t, contentCallback(t, "2", "richText", `{"richText":[{"text":"请看这张图"},{"type":"picture","downloadCode":"rt-code"}]}`, true))
	if mixed.UnsupportedContent || mixed.Text != "请看这张图" || len(mixed.Attachments) != 1 || mixed.Attachments[0].Kind != "image" {
		t.Fatalf("mixed=%+v", mixed)
	}
	if strings.Contains(string(mixed.Payload), "rt-code") {
		t.Fatal("richText downloadCode leaked into payload")
	}
	if _, handled := setupCommand(mixed); handled {
		t.Fatal("richText with attachments must not trigger setupCommand")
	}

	// Verify file message extracts fileName.
	fileEvent := handleContentCallback(t, contentCallback(t, "1", "file", `{"downloadCode":"file-secret","fileName":"report.pdf"}`, false))
	if len(fileEvent.Attachments) != 1 || fileEvent.Attachments[0].Kind != "file" || fileEvent.Attachments[0].Name != "report.pdf" {
		t.Fatalf("fileEvent=%+v", fileEvent)
	}

	// Download checks cache + exchange + fetch; test uses validHTTPSDownloadURL helper separately and direct request via TLS server.
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("SECURE_CONTENT"))
	}))
	defer tlsSrv.Close()
	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.0/oauth2/accessToken":
			_, _ = w.Write([]byte(`{"accessToken":"tok"}`))
		case "/v1.0/robot/messageFiles/download":
			_ = json.NewDecoder(r.Body).Decode(&dlReq)
			_, _ = w.Write([]byte(`{"downloadUrl":"` + tlsSrv.URL + `/blob"}`))
		}
	}))
	defer apiSrv.Close()

	// Route TLS blob requests through tlsSrv.Client(), API requests through apiSrv.Client().
	client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Scheme == "https" {
			return tlsSrv.Client().Transport.RoundTrip(r)
		}
		return apiSrv.Client().Transport.RoundTrip(r)
	})}
	data, err := downloadMessageResource(t.Context(), client, apiSrv.URL, "app", "secret", "robot", fileEvent.Attachments[0])
	if err != nil || string(data) != "SECURE_CONTENT" || dlReq["downloadCode"] != "file-secret" || dlReq["robotCode"] != "robot" {
		t.Fatalf("data=%q err=%v dlReq=%v", data, err, dlReq)
	}
}

func TestDingTalkSendBotMediaUploadsAndDispatches(t *testing.T) {
	var sentBody map[string]string
	var uploadType string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.0/oauth2/accessToken":
			_, _ = w.Write([]byte(`{"accessToken":"tok"}`))
		case "/media/upload":
			uploadType = r.URL.Query().Get("type")
			_, _ = w.Write([]byte(`{"errcode":0,"media_id":"@lADP_123"}`))
		case "/v1.0/robot/groupMessages/send":
			_ = json.NewDecoder(r.Body).Decode(&sentBody)
			_, _ = w.Write([]byte(`{"processQueryKey":"pk-media"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	a, err := New(config(&receiptStore{}))
	if err != nil {
		t.Fatal(err)
	}
	a.apiBase = srv.URL
	a.oapiBase = srv.URL
	a.client = srv.Client()
	a.mu.Lock()
	a.ready = true
	a.mu.Unlock()

	reply := imgateway.Reply{
		ID: "r1", Provider: "dingtalk", TenantID: "app", ChatID: "cid-1", ChatType: imgateway.ChatTypeGroup,
		ConnectionID: "conn", ManagedAgentID: "role", ExternalScope: "app", ExternalBotID: "robot", BindingGeneration: 1,
	}
	if err := a.SendBotMedia(t.Context(), reply, imgateway.OutboundMedia{Name: "shot.png", MimeType: "image/png", Data: []byte("png")}); err != nil {
		t.Fatal(err)
	}
	if uploadType != "image" || sentBody["msgKey"] != "sampleImageMsg" || !strings.Contains(sentBody["msgParam"], "@lADP_123") {
		t.Fatalf("image uploadType=%s sentBody=%v", uploadType, sentBody)
	}

	if err := a.SendBotMedia(t.Context(), reply, imgateway.OutboundMedia{Name: "out.csv", MimeType: "text/csv", Data: []byte("a,b")}); err != nil {
		t.Fatal(err)
	}
	if uploadType != "file" || sentBody["msgKey"] != "sampleFile" || !strings.Contains(sentBody["msgParam"], `"fileType":"csv"`) {
		t.Fatalf("file uploadType=%s sentBody=%v", uploadType, sentBody)
	}
}
