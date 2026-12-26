package lark

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	oapi "github.com/larksuite/oapi-sdk-go/v3"
	channeltypes "github.com/larksuite/oapi-sdk-go/v3/channel/types"
)

func TestAttachmentsKeepOriginalMessageResourceAndRejectUnsafeKeys(t *testing.T) {
	m := &channeltypes.NormalizedMessage{MessageID: "om-file", ChatID: "oc-chat", ChatType: "group", EventID: "event", UserID: "unbound", RawContentType: "file", Content: `{"file_key":"file-x","file_name":"report.docx"}`}
	e, err := normalizeSDKMessage("lark", "tenant", m)
	if err != nil || len(e.Attachments) != 1 || !e.UnsupportedContent || e.Attachments[0].Name != "report.docx" || e.Attachments[0].MessageID != "om-file" {
		t.Fatalf("%+v %v", e, err)
	}
	m.Resources = []channeltypes.Resource{{Type: "image", FileKey: "img-x"}, {Type: "image", FileKey: "img-x"}, {Type: "file", FileKey: "../escape"}, {Type: "audio", FileKey: "audio"}}
	if a := normalizedAttachments("lark", "tenant", m); len(a) != 1 || a[0].Kind != "image" {
		t.Fatalf("%+v", a)
	}
	m.RawContentType = "post"
	e, err = normalizeSDKMessage("lark", "tenant", m)
	if err != nil || len(e.Attachments) != 1 || e.UnsupportedContent {
		t.Fatalf("%+v %v", e, err)
	}
	if _, err = DownloadMessageResource(t.Context(), SDKConfig{AppID: "app", AppSecret: "secret", Domain: "https://evil.invalid"}, e.Attachments[0]); err == nil {
		t.Fatal("arbitrary domain")
	}
}

func TestMessageResourceDownloadUsesMessageEndpointAndLimitsBeforeSDKBuffer(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   error
	}{{"ok", 200, "document-bytes", nil}, {"denied", 403, `{"code":234003,"msg":"file not in message"}`, ErrResourceAccess}, {"oversize", 200, strings.Repeat("x", resourceLimit+5), ErrResourceLimit}} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.Contains(r.URL.Path, "tenant_access_token") {
					_, _ = io.WriteString(w, `{"code":0,"tenant_access_token":"tenant-token","expire":7200}`)
					return
				}
				if r.URL.Path != "/open-apis/im/v1/messages/om-original/resources/file-x" || r.URL.Query().Get("type") != "file" || r.Header.Get("Authorization") != "Bearer tenant-token" {
					t.Errorf("wrong resource route: %s", r.URL)
				}
				if tc.status != 200 {
					w.Header().Set("Content-Type", "application/json")
				}
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()
			client := oapi.NewClient("app-"+tc.name, "secret", oapi.WithOpenBaseUrl(server.URL), oapi.WithHttpClient(&http.Client{Transport: resourceTransport{}}))
			body, err := downloadMessageResource(t.Context(), client, gc.Attachment{MessageID: "om-original", ResourceKey: "file-x", Kind: "file"})
			if !errors.Is(err, tc.want) || tc.want == nil && string(body) != tc.body {
				t.Fatalf("len=%d err=%v", len(body), err)
			}
		})
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = fmt.Fprint(w, "data") }))
	server.Close()
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, server.URL, nil)
	resp, err := (resourceTransport{}).RoundTrip(req)
	if resp != nil {
		defer func() { _ = resp.Body.Close() }()
	}
	if err == nil {
		t.Fatal("closed endpoint succeeded")
	}
}

func TestPostAttachmentsAndUnsupportedMediaInspection(t *testing.T) {
	direct := &channeltypes.NormalizedMessage{
		MessageID:      "om-post-1",
		ChatID:         "oc-chat",
		ChatType:       "p2p",
		EventID:        "evt-post-1",
		UserID:         "ou-1",
		RawContentType: "post",
		Content:        `{"title":"t","content":[[{"tag":"img","image_key":"img_a"},{"tag":"file","file_key":"file_b","file_name":"spec.pdf"},{"tag":"media","file_key":"vid_c"}]]}`,
	}
	ev, err := normalizeSDKMessage("feishu", "tenant", direct)
	if err != nil {
		t.Fatal(err)
	}
	if len(ev.Attachments) != 2 || ev.Attachments[0].Kind != "image" || ev.Attachments[0].ResourceKey != "img_a" || ev.Attachments[1].Name != "spec.pdf" {
		t.Fatalf("unexpected direct post attachments: %+v", ev.Attachments)
	}
	if got := InspectUnsupportedMedia(ev.Payload); len(got) != 1 || got[0] != "media" {
		t.Fatalf("unexpected post unsupported media: %+v", got)
	}

	localized := &channeltypes.NormalizedMessage{
		MessageID:      "om-post-2",
		ChatID:         "oc-chat",
		ChatType:       "group",
		EventID:        "evt-post-2",
		UserID:         "ou-1",
		RawContentType: "post",
		Content:        `{"zh_cn":{"title":"t","content":[[{"tag":"img","image_key":"img_zh"},{"tag":"img","image_key":"img_zh"},{"tag":"img","image_key":"../bad"}]]}}`,
	}
	evLoc, err := normalizeSDKMessage("lark", "tenant", localized)
	if err != nil || len(evLoc.Attachments) != 1 || evLoc.Attachments[0].ResourceKey != "img_zh" {
		t.Fatalf("unexpected localized post attachments: %+v %v", evLoc.Attachments, err)
	}

	for _, kind := range []string{"audio", "media", "merge_forward"} {
		msg := &channeltypes.NormalizedMessage{
			MessageID:      "om-" + kind,
			ChatID:         "oc-chat",
			ChatType:       "p2p",
			EventID:        "evt-" + kind,
			UserID:         "ou-1",
			RawContentType: kind,
			Content:        `{}`,
		}
		unsupportedEv, uErr := normalizeSDKMessage("feishu", "tenant", msg)
		if uErr != nil || !unsupportedEv.UnsupportedContent {
			t.Fatalf("%s normalize failed: %+v %v", kind, unsupportedEv, uErr)
		}
		if got := InspectUnsupportedMedia(unsupportedEv.Payload); len(got) != 1 || got[0] != kind {
			t.Fatalf("%s inspect failed: %+v", kind, got)
		}
	}
	if MaxMessageResourceBytes != 16<<20 || resourceLimit != 16<<20 {
		t.Fatalf("unexpected resource limit: %d", resourceLimit)
	}
}
