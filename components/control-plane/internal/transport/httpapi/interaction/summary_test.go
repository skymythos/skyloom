package interactionhttp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	domain "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/interaction"
)

type summaryProbe struct {
	*testService
	revision string
	observed time.Time
}

func (s *summaryProbe) List(_ context.Context, scope domain.Scope, o domain.ListOptions) (domain.ItemPage, error) {
	s.calls++
	s.options = o
	page := domain.ItemPage{Items: []domain.Item{{ItemID: "one", ObservedAt: s.observed}}, NextCursor: "next", KnownCount: 1, AsOf: s.observed, SnapshotVersion: s.revision}
	if o.Window.Valid(o.Limit) {
		digest, err := page.SummaryDigest(scope, o.Cursor, o.Limit)
		if err != nil {
			return domain.ItemPage{}, err
		}
		page.WindowDigests = []string{digest, strings.Repeat("c", 64)}
	}
	return page, s.err
}

func TestInboxWindowHTTPCompatibility(t *testing.T) {
	s := &summaryProbe{testService: &testService{}, revision: strings.Repeat("a", 64), observed: time.Now()}
	handler := New(s, s)
	read := func(query, tag, window string, summary bool) *httptest.ResponseRecorder {
		t.Helper()
		r := request(http.MethodGet, prefix+"item-list?workspaceId=ws-a&limit=100"+query, "", true)
		if summary {
			r.Header.Set("X-Fusion-Inbox-View", "summary-v1")
		}
		r.Header.Set("If-None-Match", tag)
		r.Header.Set(inboxWindowHeader, window)
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, r)
		return out
	}
	first := read("", "", "", true)
	tag := first.Header().Get("ETag")
	if first.Code != 200 || !strings.HasPrefix(tag, `W/"inbox-v1-`) || first.Header().Get(inboxWindowHeader) != "" {
		t.Fatalf("first: %+v", first)
	}
	window := "v1.2." + s.revision
	s.revision = strings.Repeat("b", 64)
	s.observed = s.observed.Add(time.Second)
	cached := read("", tag, window, true)
	if cached.Code != 304 || cached.Body.Len() != 0 || cached.Header().Get("ETag") != tag || cached.Header().Get("X-Fusion-Inbox-Revision") != s.revision ||
		cached.Header().Get(inboxWindowHeader) != "v1."+tag[len(`W/"inbox-v1-`):len(tag)-1]+"."+strings.Repeat("c", 64) {
		t.Fatalf("conditional: %+v", cached)
	}
	for _, raw := range []string{"v1.21." + s.revision, "v1.1." + s.revision, "v1.02." + s.revision, "v2.2." + s.revision, "v1.2.truncated", "v1.2." + strings.Repeat("x", 64)} {
		if out := read("", "", raw, true); out.Code != 200 || s.options.Window.KnownRevision != "" || out.Header().Get(inboxWindowHeader) != "" {
			t.Fatalf("bad header %q: %+v", raw, out)
		}
	}
	for _, query := range []string{"&cursor=changed", "&taskId=other"} {
		if out := read(query, tag, window, true); out.Code != 200 || s.options.Window.KnownRevision != "" {
			t.Fatalf("wrong scope %s: %+v", query, out)
		}
	}
	if out := read("", tag, window, false); out.Code != 200 || s.options.Window.KnownRevision != "" || out.Header().Get("ETag") != "" {
		t.Fatal("legacy request used summary")
	}
	s.revision = ""
	if out := read("", tag, window, true); out.Code != 200 || out.Header().Get("ETag") != "" || out.Header().Get(inboxWindowHeader) != "" {
		t.Fatal("missing revision reused stale page")
	}
	s.err = domain.ErrForbidden
	if out := read("", tag, window, true); out.Code != 403 || out.Header().Get("ETag") != "" || out.Header().Get(inboxWindowHeader) != "" {
		t.Fatal("authorization not rechecked")
	}
}

func TestMixedInboxWindowShapeAndLimit(t *testing.T) {
	revision := strings.Repeat("a", 64)
	for _, tc := range []struct {
		prefix             string
		limit, full, small int
	}{
		{"v2.0.2.", 20, 0, 2}, {"v2.0.100.", 20, 0, 100}, {"v2.19.5.", 100, 19, 5},
		{"v2.0.1.", 20, 0, 0}, {"v2.0.101.", 20, 0, 0}, {"v2.20.1.", 100, 0, 0}, {"v2.19.6.", 100, 0, 0},
		{"v2.1.1.", 20, 0, 0}, {"v2.0.3.", 100, 0, 0}, {"v2.1.00.", 100, 0, 0}, {"v2.01.2.", 100, 0, 0},
		{"v2.0.02.", 20, 0, 0}, {"v1.3.", 20, 0, 0}, {"v2.3.0.", 100, 0, 0}, {"v2.1.2.", 50, 0, 0},
	} {
		w := summaryWindow(tc.prefix+revision, tc.limit)
		if w.FullPages != tc.full || w.SmallPages != tc.small || (w.KnownRevision != "") != (tc.small > 0) {
			t.Errorf("%+v got %+v", tc, w)
		}
	}
	tags := make([]string, 100)
	for i := range tags {
		tags[i] = revision
	}
	out := httptest.NewRecorder()
	writeWindow(out, tags, summaryWindow("v2.0.100."+revision, 20), revision)
	if got := out.Header().Get(inboxWindowHeader); got != "v2"+strings.Repeat("."+revision[:32], 100) || len(got) != 3302 {
		t.Fatal("wrong compact window")
	}
	s := &summaryProbe{testService: &testService{}, revision: strings.Repeat("b", 64)}
	h := New(s, s)
	r := request(http.MethodGet, prefix+"item-list?workspaceId=ws-a&limit=20", "", true)
	r.Header.Set("X-Fusion-Inbox-View", "summary-v1")
	r.Header.Set(inboxWindowHeader, "v2.0.100."+revision)
	first := httptest.NewRecorder()
	h.ServeHTTP(first, r)
	tag := first.Header().Get("ETag")
	r.Header.Set("If-None-Match", tag)
	second := httptest.NewRecorder()
	h.ServeHTTP(second, r)
	if first.Code != 200 || second.Code != 304 || second.Body.Len() != 0 || second.Header().Get(inboxWindowHeader) != "v2."+strings.TrimPrefix(tag, `W/"inbox-v1-`)[:32]+"."+strings.Repeat("c", 32) {
		t.Fatal("missing 20-row page proof on 304")
	}
}
