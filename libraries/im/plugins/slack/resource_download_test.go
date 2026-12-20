package slack

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
)

const goodFileInfo = `{"ok":true,"file":{"id":"F1","size":4,"url_private_download":"https://files.slack.com/files-pri/T1/F1/report","shares":{"private":{"C1":[{"ts":"12.3"}]}}}}`

func resourceClient(t *testing.T, info, body string, calls *int) *http.Client {
	t.Helper()
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		*calls++
		if r.Header.Get("Authorization") != "Bearer token" {
			t.Fatal("missing token")
		}
		data := body
		if r.URL.Host == "slack.com" && r.URL.Path == "/api/files.info" {
			if r.URL.Query().Get("file") != "F1" {
				t.Fatalf("file=%s", r.URL.RawQuery)
			}
			data = info
		} else if r.URL.Host != "files.slack.com" {
			t.Fatalf("unexpected host %s", r.URL.Host)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(data)), Header: http.Header{}}, nil
	})}
}

func TestDownloadResourceRequiresFileAndMessageOwnership(t *testing.T) {
	attachment := groupcontext.Attachment{MessageID: "12.3", ResourceKey: "F1", Kind: "file"}
	for _, tc := range []struct {
		name, info, chat string
		want             error
		calls            int
	}{
		{"allowed", goodFileInfo, "C1", nil, 2},
		{"other channel", goodFileInfo, "C2", ErrResourceAccess, 1},
		{"other message", strings.Replace(goodFileInfo, "12.3", "12.4", 1), "C1", ErrResourceAccess, 1},
		{"other file", strings.Replace(goodFileInfo, `"id":"F1"`, `"id":"F2"`, 1), "C1", ErrResourceAccess, 1},
		{"outside url", strings.Replace(goodFileInfo, "files.slack.com", "evil.example", 1), "C1", ErrResourceAccess, 1},
		{"host suffix", strings.Replace(goodFileInfo, "files.slack.com", "files.slack.com.evil.example", 1), "C1", ErrResourceAccess, 1},
		{"http", strings.Replace(goodFileInfo, "https://files", "http://files", 1), "C1", ErrResourceAccess, 1},
		{"external file", strings.Replace(goodFileInfo, `"size":4`, `"size":4,"is_external":true`, 1), "C1", ErrResourceAccess, 1},
		{"too large", strings.Replace(goodFileInfo, `"size":4`, `"size":8388609`, 1), "C1", ErrResourceLimit, 1},
		{"missing permission", `{"ok":false,"error":"missing_scope"}`, "C1", ErrResourceAccess, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			body, err := downloadMessageResource(t.Context(), resourceClient(t, tc.info, "data", &calls), "token", tc.chat, attachment)
			if !errors.Is(err, tc.want) || calls != tc.calls || tc.want == nil && string(body) != "data" {
				t.Fatalf("body=%q err=%v calls=%d", body, err, calls)
			}
		})
	}
}

func TestDownloadResourceEnforcesResponseLimitAndRedirect(t *testing.T) {
	attachment := groupcontext.Attachment{MessageID: "12.3", ResourceKey: "F1", Kind: "file"}
	calls := 0
	client := resourceClient(t, goodFileInfo, strings.Repeat("x", resourceLimit+1), &calls)
	if _, err := downloadMessageResource(t.Context(), client, "token", "C1", attachment); !errors.Is(err, ErrResourceLimit) {
		t.Fatalf("limit=%v", err)
	}
	calls = 0
	client = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host == "slack.com" {
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(goodFileInfo))}, nil
		}
		return &http.Response{StatusCode: 302, Header: http.Header{"Location": []string{"https://evil.example/steal"}}, Body: io.NopCloser(strings.NewReader(""))}, nil
	})}
	if _, err := downloadMessageResource(context.Background(), client, "token", "C1", attachment); !errors.Is(err, ErrResourceUnavailable) || calls != 2 {
		t.Fatalf("redirect=%v calls=%d", err, calls)
	}
}
