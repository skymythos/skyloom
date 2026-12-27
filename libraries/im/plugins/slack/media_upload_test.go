package slack

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

func TestSlackSendBotMediaThreeStepAndInboundImageKind(t *testing.T) {
	a, _, _, _ := fixture(t)
	var steps []string
	var uploadedBody string
	var uploadAuth string
	var completePayload map[string]any
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/files.getUploadURLExternal":
			steps = append(steps, "init")
			_ = r.ParseForm()
			if r.Form.Get("filename") != "chart.png" || r.Form.Get("length") != "8" {
				t.Errorf("unexpected init form: %v", r.Form)
			}
			_, _ = w.Write([]byte(`{"ok":true,"upload_url":"` + srv.URL + `/upload/1","file_id":"F-UP-1"}`))
		case "/upload/1":
			steps = append(steps, "upload")
			uploadAuth = r.Header.Get("Authorization")
			raw, _ := io.ReadAll(r.Body)
			uploadedBody = string(raw)
			w.WriteHeader(http.StatusOK)
		case "/api/files.completeUploadExternal":
			steps = append(steps, "complete")
			_ = json.NewDecoder(r.Body).Decode(&completePayload)
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	a.apiBase = srv.URL + "/api/"
	a.allowCustomWSHost = true
	a.client = srv.Client()

	reply := imgateway.Reply{
		ID:                "r-media",
		Provider:          "slack",
		TenantID:          "T1",
		ChatID:            "C1",
		ChatType:          imgateway.ChatTypeGroup,
		ReplyTo:           "123.45",
		Threaded:          true,
		ConnectionID:      a.cfg.RoleIngress.ConnectionID,
		ManagedAgentID:    a.cfg.RoleIngress.ManagedAgentID,
		ExternalScope:     a.cfg.RoleIngress.ExternalScope,
		ExternalBotID:     a.cfg.RoleIngress.ExternalBotID,
		BindingGeneration: a.cfg.RoleIngress.BindingGeneration,
	}
	err := a.SendBotMedia(t.Context(), reply, imgateway.OutboundMedia{
		Name:     "chart.png",
		MimeType: "image/png",
		Data:     []byte("PNGDATA!"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(steps, ",") != "init,upload,complete" || uploadedBody != "PNGDATA!" || uploadAuth != "" {
		t.Fatalf("steps=%v body=%q auth=%q", steps, uploadedBody, uploadAuth)
	}
	if completePayload["channel_id"] != "C1" || completePayload["thread_ts"] != "123.45" {
		t.Fatalf("completePayload=%v", completePayload)
	}

	// Verify inbound image mimetype classifies Kind as "image" and validResourceReference accepts it.
	var ev envelope
	ev.Team = "T1"
	ev.Event.Channel = "C1"
	ev.Event.TS = "123.99"
	ev.Event.Files = []struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		Mimetype string `json:"mimetype"`
	}{{ID: "F999", Name: "pic.png", Mimetype: "image/png"}}
	atts := ev.messageAttachments()
	if len(atts) != 1 || atts[0].Kind != "image" || !validResourceReference("C1", atts[0]) {
		t.Fatalf("atts=%+v", atts)
	}
	if !validResourceReference("C1", groupcontext.Attachment{ResourceKey: "F1", MessageID: "1.0", Kind: "file"}) {
		t.Fatal("expected file kind valid")
	}
}
